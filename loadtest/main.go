package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

var level1 = []string{"teamA", "teamB", "teamC", "teamD", "ops", "finance"}
var level2 = []string{"logs", "backups", "reports", "uploads", "cache", "tmp"}
var level3 = []string{"2024", "2025", "2026", "daily", "weekly", "adhoc"}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("missing required environment variable %s", key)
	}
	return v
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func randomKey(r *rand.Rand, id int) string {
	p1 := level1[r.Intn(len(level1))]
	p2 := level2[r.Intn(len(level2))]
	p3 := level3[r.Intn(len(level3))]
	return fmt.Sprintf("%s/%s/%s/obj-%d-%d.bin", p1, p2, p3, time.Now().UnixNano(), id)
}

func main() {
	count := flag.Int("count", 20000, "number of objects to upload")
	concurrency := flag.Int("concurrency", 32, "number of concurrent upload workers")
	minSize := flag.Int("min-size", 100, "minimum object size in bytes")
	maxSize := flag.Int("max-size", 5000, "maximum object size in bytes")
	flag.Parse()

	if *maxSize < *minSize {
		log.Fatalf("max-size (%d) must be >= min-size (%d)", *maxSize, *minSize)
	}

	endpoint := mustEnv("CEPH_S3_ENDPOINT")
	accessKey := mustEnv("CEPH_S3_ACCESS_KEY")
	secretKey := mustEnv("CEPH_S3_SECRET_KEY")
	bucket := mustEnv("CEPH_S3_BUCKET")
	region := getenv("CEPH_S3_REGION", "default")

	httpClient := &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        *concurrency * 2,
			MaxIdleConnsPerHost: *concurrency * 2,
		},
	}

	client := s3.New(s3.Options{
		Region:       region,
		BaseEndpoint: aws.String(endpoint),
		Credentials:  credentials.NewStaticCredentialsProvider(accessKey, secretKey, ""),
		UsePathStyle: true,
		HTTPClient:   httpClient,
	})

	log.Printf("uploading %d objects to s3://%s (endpoint=%s, concurrency=%d, size=%d-%d bytes)",
		*count, bucket, endpoint, *concurrency, *minSize, *maxSize)

	jobs := make(chan int)
	var done, failed int64
	start := time.Now()

	worker := func(workerID int) {
		r := rand.New(rand.NewSource(time.Now().UnixNano() + int64(workerID)))
		buf := make([]byte, *maxSize)
		for id := range jobs {
			size := *minSize
			if *maxSize > *minSize {
				size += r.Intn(*maxSize - *minSize + 1)
			}
			r.Read(buf[:size])
			key := randomKey(r, id)

			_, err := client.PutObject(context.Background(), &s3.PutObjectInput{
				Bucket: aws.String(bucket),
				Key:    aws.String(key),
				Body:   bytes.NewReader(buf[:size]),
			})
			if err != nil {
				atomic.AddInt64(&failed, 1)
				log.Printf("upload failed for %s: %v", key, err)
				continue
			}
			n := atomic.AddInt64(&done, 1)
			if n%1000 == 0 {
				elapsed := time.Since(start)
				log.Printf("progress: %d/%d (%.0f obj/s)", n, *count, float64(n)/elapsed.Seconds())
			}
		}
	}

	for w := 0; w < *concurrency; w++ {
		go worker(w)
	}
	for i := 0; i < *count; i++ {
		jobs <- i
	}
	close(jobs)

	for atomic.LoadInt64(&done)+atomic.LoadInt64(&failed) < int64(*count) {
		time.Sleep(200 * time.Millisecond)
	}

	elapsed := time.Since(start)
	log.Printf("done: %d succeeded, %d failed, in %s (%.0f obj/s)",
		atomic.LoadInt64(&done), atomic.LoadInt64(&failed), elapsed, float64(*count)/elapsed.Seconds())
}
