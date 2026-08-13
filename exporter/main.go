package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	prefixBytes = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "ceph_bucket_prefix_bytes",
		Help: "Total size in bytes of objects under a bucket prefix.",
	}, []string{"bucket", "prefix"})

	prefixObjects = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "ceph_bucket_prefix_objects",
		Help: "Number of objects under a bucket prefix.",
	}, []string{"bucket", "prefix"})

	scrapeDuration = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "ceph_bucket_scrape_duration_seconds",
		Help: "Duration in seconds of the last bucket scan.",
	})

	scrapeErrors = promauto.NewCounter(prometheus.CounterOpts{
		Name: "ceph_bucket_scrape_errors_total",
		Help: "Number of failed bucket scans.",
	})

	lastScrapeSuccess = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "ceph_bucket_last_scrape_success",
		Help: "1 if the last bucket scan succeeded, 0 otherwise.",
	})
)

type config struct {
	endpoint    string
	accessKey   string
	secretKey   string
	bucket      string
	region      string
	delimiter   string
	prefixDepth int
	listenAddr  string
	interval    time.Duration
}

func loadConfig() config {
	depth, err := strconv.Atoi(getenv("PREFIX_DEPTH", "1"))
	if err != nil || depth < 1 {
		depth = 1
	}
	interval, err := time.ParseDuration(getenv("SCRAPE_INTERVAL", "30s"))
	if err != nil {
		interval = 30 * time.Second
	}
	return config{
		endpoint:    mustEnv("CEPH_S3_ENDPOINT"),
		accessKey:   mustEnv("CEPH_S3_ACCESS_KEY"),
		secretKey:   mustEnv("CEPH_S3_SECRET_KEY"),
		bucket:      mustEnv("CEPH_S3_BUCKET"),
		region:      getenv("CEPH_S3_REGION", "default"),
		delimiter:   getenv("PREFIX_DELIMITER", "/"),
		prefixDepth: depth,
		listenAddr:  getenv("LISTEN_ADDR", ":9090"),
		interval:    interval,
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("missing required environment variable %s", key)
	}
	return v
}

func newS3Client(cfg config) *s3.Client {
	return s3.New(s3.Options{
		Region:       cfg.region,
		BaseEndpoint: aws.String(cfg.endpoint),
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.accessKey, cfg.secretKey, ""),
		UsePathStyle: true,
	})
}

// prefixOf reduces key to its leading `depth` delimiter-separated components.
// Keys with fewer components than depth collapse to "" (reported by callers as "(root)").
func prefixOf(key, delimiter string, depth int) string {
	if delimiter == "" {
		return ""
	}
	parts := strings.Split(key, delimiter)
	if len(parts) <= depth {
		return strings.Join(parts[:len(parts)-1], delimiter)
	}
	return strings.Join(parts[:depth], delimiter)
}

func scan(ctx context.Context, client *s3.Client, cfg config) (map[string]int64, map[string]int64, error) {
	bytesByPrefix := map[string]int64{}
	objectsByPrefix := map[string]int64{}

	var continuationToken *string
	for {
		out, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket:            aws.String(cfg.bucket),
			ContinuationToken: continuationToken,
		})
		if err != nil {
			return nil, nil, err
		}
		for _, obj := range out.Contents {
			key := aws.ToString(obj.Key)
			prefix := prefixOf(key, cfg.delimiter, cfg.prefixDepth)
			if prefix == "" {
				prefix = "(root)"
			}
			var size int64
			if obj.Size != nil {
				size = *obj.Size
			}
			bytesByPrefix[prefix] += size
			objectsByPrefix[prefix]++
		}
		if out.IsTruncated == nil || !*out.IsTruncated {
			break
		}
		continuationToken = out.NextContinuationToken
	}
	return bytesByPrefix, objectsByPrefix, nil
}

// refresh re-scans the bucket and updates gauges, clearing any prefix labels
// that disappeared since the previous scan so stale series don't linger.
func refresh(ctx context.Context, client *s3.Client, cfg config, mu *sync.Mutex, known map[string]bool) {
	start := time.Now()
	bytesByPrefix, objectsByPrefix, err := scan(ctx, client, cfg)
	if err != nil {
		log.Printf("scan failed: %v", err)
		scrapeErrors.Inc()
		lastScrapeSuccess.Set(0)
		return
	}

	mu.Lock()
	defer mu.Unlock()

	seen := map[string]bool{}
	for prefix, size := range bytesByPrefix {
		prefixBytes.WithLabelValues(cfg.bucket, prefix).Set(float64(size))
		prefixObjects.WithLabelValues(cfg.bucket, prefix).Set(float64(objectsByPrefix[prefix]))
		seen[prefix] = true
	}
	for prefix := range known {
		if !seen[prefix] {
			prefixBytes.DeleteLabelValues(cfg.bucket, prefix)
			prefixObjects.DeleteLabelValues(cfg.bucket, prefix)
		}
	}
	for k := range known {
		delete(known, k)
	}
	for k := range seen {
		known[k] = true
	}

	scrapeDuration.Set(time.Since(start).Seconds())
	lastScrapeSuccess.Set(1)
	log.Printf("scan complete: %d prefixes in %s", len(bytesByPrefix), time.Since(start))
}

func main() {
	cfg := loadConfig()
	client := newS3Client(cfg)

	var mu sync.Mutex
	known := map[string]bool{}
	ctx := context.Background()

	refresh(ctx, client, cfg, &mu, known)

	ticker := time.NewTicker(cfg.interval)
	go func() {
		for range ticker.C {
			refresh(ctx, client, cfg, &mu, known)
		}
	}()

	http.Handle("/metrics", promhttp.Handler())
	log.Printf("listening on %s (bucket=%s endpoint=%s interval=%s prefixDepth=%d)",
		cfg.listenAddr, cfg.bucket, cfg.endpoint, cfg.interval, cfg.prefixDepth)
	log.Fatal(http.ListenAndServe(cfg.listenAddr, nil))
}
