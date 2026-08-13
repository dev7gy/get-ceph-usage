# get-ceph-usage

Ceph 오브젝트 스토리지(RGW/S3)에서 **버킷 내 프리픽스별 디스크 사용량**을 Prometheus 메트릭으로 노출하는 Go 익스포터를 만들고, 그 인터페이스와 "버킷을 전체 리스팅해서 프리픽스별로 합산한다"는 접근 방식이 오브젝트 수가 늘어나도 버티는지를 검증하기 위한 로컬 실험 환경입니다.

로컬 Docker만으로 다음을 한 번에 띄웁니다.

- 단일 노드 Ceph 데모 클러스터 (RGW/S3 API 포함)
- 프리픽스별 사용량 익스포터 (Go, Prometheus 메트릭 노출)
- Prometheus (익스포터 스크레이프)
- Grafana (대시보드 자동 프로비저닝)
- 대량 오브젝트를 빠르게 채워 넣는 부하 테스트 도구

## 사전 준비

- Docker / Docker Compose
- (Apple Silicon Mac의 경우) `ceph-demo`는 amd64 전용 이미지라 에뮬레이션으로 실행됩니다. 느리지만 정상 동작합니다.

## Quickstart

```bash
git clone <this-repo-url>
cd get-ceph-usage
docker compose up -d --build
```

최초 기동 시 Ceph 클러스터 부트스트랩(모니터/OSD/RGW 초기화 및 `test-bucket` 생성)에 30초~1분 정도 걸립니다. 완료될 때까지 기다립니다.

```bash
docker logs -f ceph-demo | grep "Bucket 's3://test-bucket/' created"
```

기동이 끝나면 아래 주소로 접근할 수 있습니다.

| 서비스 | 주소 | 비고 |
| --- | --- | --- |
| Ceph RGW (S3 API) | http://localhost:8080 | |
| 익스포터 메트릭 | http://localhost:9090/metrics | |
| Prometheus | http://localhost:9091 | |
| Grafana | http://localhost:3000 | 로그인 없이 익명 Editor로 바로 접근 (데모 전용 설정) |

Grafana에 접속하면 **Dashboards → Ceph Bucket Usage Exporter** 대시보드가 이미 만들어져 있습니다.

테스트용 오브젝트가 하나도 없는 상태이므로, 아래 "테스트 데이터 채우기"로 몇 개 넣어보면 대시보드에 값이 찍히는 걸 바로 확인할 수 있습니다.

```bash
./scripts/seed-random-objects.sh 50
```

## 저장소 구성

- `docker-compose.yml` — `ceph-demo`(RGW 포함 단일 노드 Ceph), `exporter`(익스포터), `prometheus`, `grafana`, `loadtest`(옵션 프로필) 서비스 정의
- `exporter/` — 익스포터 소스(`main.go`)와 `Dockerfile`
- `loadtest/` — 버킷에 대량의 오브젝트를 동시성 있게 채워 넣는 부하 테스트 도구(`main.go`)와 `Dockerfile`
- `scripts/seed-random-objects.sh` — 소량 테스트용으로 버킷에 3중첩 프리픽스의 랜덤 오브젝트를 채워 넣는 셸 스크립트
- `scripts/test-tenant-bucket-isolation.sh` — RGW 테넌트 단위로 버킷/사용량이 격리되는지 재현·검증하는 셸 스크립트
- `prometheus/prometheus.yml` — 익스포터를 스크레이프하는 Prometheus 설정
- `grafana/provisioning/` — Grafana datasource/대시보드 자동 프로비저닝 설정

## Ceph 데모 클러스터 (`ceph-demo`)

RGW(S3 API)를 포함한 단일 노드 Ceph 클러스터입니다. 아래는 데모 전용 고정 자격 증명입니다.

| 항목 | 값 |
| --- | --- |
| Endpoint (호스트에서) | `http://localhost:8080` |
| Endpoint (다른 컨테이너에서) | `http://ceph-demo:8080` |
| Access Key | `devaccesskey` |
| Secret Key | `devsecretkey` |
| Bucket | `test-bucket` |

컨테이너 안에는 위 자격 증명으로 이미 설정된 `s3cmd`가 있어 바로 조회/업로드에 쓸 수 있습니다.

```bash
docker exec ceph-demo s3cmd ls s3://test-bucket          # 버킷 내 오브젝트 목록
docker exec ceph-demo radosgw-admin bucket stats --bucket=test-bucket   # 버킷 통계 (RGW 관리 API)
docker exec ceph-demo ceph -s                              # 클러스터 상태
```

## 익스포터 (`exporter`)

버킷의 오브젝트를 `ListObjectsV2`로 전부 순회하며, 키를 구분자 기준으로 잘라 만든 프리픽스별로 바이트/오브젝트 수를 합산하고, 이를 주기적으로 갱신해 `/metrics`로 노출합니다.

`docker-compose.yml`의 `exporter` 서비스 환경 변수로 동작을 조정합니다.

| 환경 변수 | 기본값 | 설명 |
| --- | --- | --- |
| `CEPH_S3_ENDPOINT` | `http://ceph-demo:8080` | S3 엔드포인트 |
| `CEPH_S3_ACCESS_KEY` | `devaccesskey` | 액세스 키 |
| `CEPH_S3_SECRET_KEY` | `devsecretkey` | 시크릿 키 |
| `CEPH_S3_BUCKET` | `test-bucket` | 대상 버킷 |
| `CEPH_S3_REGION` | `default` | S3 리전 (RGW는 임의값 허용) |
| `PREFIX_DELIMITER` | `/` | 프리픽스 구분자 |
| `PREFIX_DEPTH` | `1` | 프리픽스로 묶을 구분자 단계 수 (예: `2`면 `teamA/logs`까지 묶음) |
| `SCRAPE_INTERVAL` | `30s` | 버킷 재스캔 주기 |
| `LISTEN_ADDR` | `:9090` | 메트릭 HTTP 서버 주소 |

환경 변수를 바꾼 뒤에는 재기동이 필요합니다.

```bash
docker compose up -d
```

### 노출 메트릭

| 메트릭 | 타입 | 설명 |
| --- | --- | --- |
| `ceph_bucket_prefix_bytes{bucket, prefix}` | gauge | 프리픽스 하위 오브젝트 총 바이트 |
| `ceph_bucket_prefix_objects{bucket, prefix}` | gauge | 프리픽스 하위 오브젝트 개수 |
| `ceph_bucket_scrape_duration_seconds` | gauge | 마지막 버킷 스캔 소요 시간(초) — 오브젝트 수에 따라 이 값이 어떻게 변하는지가 이 프로젝트의 핵심 관심사입니다 |
| `ceph_bucket_scrape_errors_total` | counter | 스캔 실패 횟수 |
| `ceph_bucket_last_scrape_success` | gauge | 마지막 스캔 성공 여부 (1/0) |

```bash
curl -s http://localhost:9090/metrics | grep ceph_bucket
```

## 테스트 데이터 채우기 (소량)

`scripts/seed-random-objects.sh`는 `ceph-demo` 컨테이너 안에서 `level1/level2/level3/obj-*.bin` 형태의 3중첩 키를 랜덤 조합(팀명 × 카테고리 × 기간, 각 6종)으로 생성하고, 지정한 크기 범위의 랜덤 바이너리 콘텐츠로 채워 `s3cmd put --recursive`로 한 번에 업로드합니다.

```bash
./scripts/seed-random-objects.sh                    # 기본: 30개, 100~20000바이트
./scripts/seed-random-objects.sh 100                 # 오브젝트 100개
./scripts/seed-random-objects.sh 100 1000 500000     # 개수, 최소 크기, 최대 크기(바이트)
```

`BUCKET`, `CONTAINER` 환경 변수로 대상 버킷/컨테이너명을 바꿀 수 있습니다.

```bash
BUCKET=test-bucket CONTAINER=ceph-demo ./scripts/seed-random-objects.sh 50
```

수백 개 이상을 채우려면 다음 "부하 테스트" 도구를 쓰는 게 훨씬 빠릅니다(이 스크립트는 `s3cmd`로 순차 업로드하므로 대량에는 느립니다).

## 테넌트/버킷 격리 검증

RGW는 테넌트(tenant) 개념을 지원합니다. 유저를 특정 테넌트에 소속시켜 만들면(`radosgw-admin user create --tenant=...`), 버킷 이름의 유일성이 테넌트 단위로 격리됩니다 — 즉 서로 다른 테넌트는 완전히 동일한 이름의 버킷을 각자 가질 수 있고, 서로의 버킷에 접근할 방법이 없습니다. 버킷별 사용량은 전체 오브젝트를 리스팅할 필요 없이 `radosgw-admin bucket stats --bucket=<tenant>/<bucket>`으로 버킷 인덱스에서 바로(즉시) 조회됩니다 — 이 저장소의 익스포터가 하는 프리픽스 단위 풀스캔과 달리 비용이 오브젝트 수에 비례하지 않습니다.

`scripts/test-tenant-bucket-isolation.sh`는 이를 실제로 재현/검증합니다: 테넌트 두 개(`tenantA`, `tenantB`)에 각각 유저를 만들고, **완전히 같은 이름**의 버킷(`shared-name`)을 양쪽에 만든 뒤 서로 다른 양의 데이터를 채우고, `radosgw-admin bucket stats`로 두 버킷의 사용량이 독립적으로 집계되는지 확인합니다. 여러 번 실행해도 안전합니다(유저/버킷이 이미 있으면 재사용, 업로드 파일명이 고정돼 있어 덮어쓰기만 일어남).

```bash
./scripts/test-tenant-bucket-isolation.sh
```

`CONTAINER`, `BUCKET_NAME`, `TENANT_A`, `TENANT_B`, `USER_A`, `USER_B` 환경 변수로 이름을 바꿀 수 있습니다.

```bash
BUCKET_NAME=my-bucket TENANT_A=orgA TENANT_B=orgB ./scripts/test-tenant-bucket-isolation.sh
```

실행 결과 예시:

```
[tenantA/shared-name]
  owner: tenantA$alice  num_objects: 3  size_actual: 36864
[tenantB/shared-name]
  owner: tenantB$bob  num_objects: 5  size_actual: 102400
```

같은 버킷 이름인데도 `owner`와 사용량이 완전히 분리되어 조회되는 것을 확인할 수 있습니다.

업로드 후 다음 스캔 주기(기본 30초)가 지나면 `/metrics`와 Grafana에 반영됩니다.

## 부하 테스트 (`loadtest`)

오브젝트가 대량으로 누적된 환경에서 "버킷 전체를 리스팅해서 프리픽스별로 합산하는" 방식이 스캔 시간 면에서 얼마나 버티는지 확인하기 위한 도구입니다. `seed-random-objects.sh`와 동일한 3중첩 프리픽스 규칙을 쓰되, Go 워커 풀로 동시에 업로드해 수만~수십만 개도 짧은 시간에 채울 수 있습니다.

기본 `docker compose up`에는 포함되지 않는 `loadtest` 프로필 서비스이므로, 아래처럼 이미지를 빌드하고 `docker compose run`으로 직접 실행합니다. 실행할 때마다 기존 오브젝트에 누적되며, 종료되면 컨테이너는 자동 삭제됩니다(`--rm`).

```bash
docker compose build loadtest
docker compose run --rm loadtest -count 50000 -concurrency 64
```

옵션:

| 플래그 | 기본값 | 설명 |
| --- | --- | --- |
| `-count` | `20000` | 업로드할 오브젝트 개수 |
| `-concurrency` | `32` | 동시 업로드 워커 수 |
| `-min-size` | `100` | 오브젝트 최소 크기(바이트) |
| `-max-size` | `5000` | 오브젝트 최대 크기(바이트) |

대규모(수십만 개) 실행 예시:

```bash
docker compose run --rm loadtest -count 500000 -concurrency 96 -min-size 200 -max-size 3000
```

실행 중 `progress: N/COUNT (obj/s)` 로그로 진행률을 볼 수 있고, 끝나면 `done: N succeeded, M failed, in <소요시간> (obj/s)`가 출력됩니다.

## 측정 결과: 이 방식은 스케일이 되는가?

이 저장소를 만든 목적 질문에 대한 실측 답입니다: **정확성은 항상 보장되지만, 스캔 시간이 버킷의 총 오브젝트 수에 선형(O(n))으로 비례해서 늘어납니다.** S3/RGW의 `ListObjectsV2`는 프리픽스별 합산 사이즈를 자체적으로 제공하지 않기 때문에, 프리픽스 depth나 구조와 무관하게 결국 버킷 전체를 순회해야 합니다.

같은 클러스터(단일 OSD, 로컬 데모)에서 `loadtest`로 오브젝트를 누적시키며 `ceph_bucket_scrape_duration_seconds`(안정 상태, 즉 업로드가 끝나고 쓰기 경합이 없을 때 값)를 측정한 결과:

| 누적 오브젝트 수 | 안정 상태 스캔 시간 | 비고 |
| --- | --- | --- |
| ~70개 | 수십 ms | |
| ~50,000개 | ~0.5초 | 대량 업로드 도중에는 일시적으로 5초까지 튐(쓰기 경합) |
| ~550,000개 | ~6초 | 대량 업로드 도중에는 일시적으로 1분 이상 튐(쓰기 경합) |

오브젝트 수가 약 11배(50,000 → 550,000) 늘 때 스캔 시간도 약 12배(0.5초 → 6초) 늘어, 대략 선형으로 비례합니다.

**시사점**: 현재 `SCRAPE_INTERVAL` 기본값(30초) 기준으로는 이 클러스터 성능 한계선(대략 초당 9만 개 오브젝트 리스팅)에서 오브젝트가 약 250만~300만 개를 넘어가면 한 번의 스캔이 스크레이프 주기보다 오래 걸리기 시작합니다. 실제 운영 규모(수백만~수십억 오브젝트)의 버킷이라면 이 접근 방식만으로는 부족하며, 다음과 같은 대안이 필요합니다.

- 버킷 전체 용량만 필요하면 `radosgw-admin bucket stats`(인덱스 기반, 즉시 응답)를 쓰고 프리픽스별 분해는 포기
- 프리픽스별 분해가 꼭 필요하면 매 스크레이프마다 전체 재스캔하는 대신, RGW bucket notification(PUT/DELETE 이벤트) 기반으로 증분 갱신
- 풀스캔 주기를 버킷 규모에 맞게 크게 늘리고, Prometheus pull과 분리된 배치 작업으로 캐시된 값을 노출

직접 규모를 더 늘려 한계선을 확인하려면 `-count`를 더 키워서 `loadtest`를 반복 실행하면 됩니다(오브젝트는 계속 누적됩니다).

## Grafana 대시보드

`docker compose up -d` 후 `http://localhost:3000` 접속 시 **Ceph Bucket Usage Exporter** 대시보드가 자동으로 프로비저닝되어 있습니다 (Dashboards 메뉴에서 확인).

패널 구성:

- **Bucket scan duration** — `ceph_bucket_scrape_duration_seconds`. 오브젝트 수가 늘어날 때 스캔 방식이 얼마나 느려지는지 보여주는 핵심 패널.
- **Total objects in bucket** — `sum(ceph_bucket_prefix_objects)`, 스캔 시간과 나란히 비교하기 위한 총 오브젝트 수.
- **Bytes by prefix / Objects by prefix** — `PREFIX_DEPTH` 기준으로 묶인 프리픽스별 누적 그래프.
- **Last scrape success / Scrape errors (total) / Total bucket bytes / Latest scan duration** — 요약 stat 패널.

Prometheus는 익스포터를 10초 주기로 스크레이프하지만(`prometheus/prometheus.yml`), 익스포터 자체의 버킷 재스캔 주기는 `SCRAPE_INTERVAL`(기본 30초)이므로 그래프 값은 30초 단위 계단 형태로 갱신됩니다.

## 정리

```bash
docker compose down        # 컨테이너만 정리 (Ceph/Prometheus/Grafana 데이터는 유지)
docker compose down -v     # 데이터 볼륨까지 완전 삭제
```

## 트러블슈팅

- **`NoSuchBucket`이 다른 컨테이너/호스트에서만 발생**: `docker-compose.yml`의 `RGW_NAME`은 실제로 접속에 쓰는 호스트명(RGW의 `rgw_dns_name`)과 일치해야 합니다. 컨테이너 간 통신은 서비스명(`ceph-demo`)을 쓰므로 `RGW_NAME=ceph-demo`로 맞춰져 있습니다. 이 값을 바꾸면 `docker compose down -v`로 볼륨을 지우고 재부트스트랩해야 반영됩니다.
- **`HEALTH_WARN` (Degraded data redundancy, OSD count 1 < osd_pool_default_size 2)**: 단일 OSD 데모 구성이라 정상입니다. 읽기/쓰기 자체에는 영향 없습니다.
- **대량 `loadtest` 실행 후 익스포터 스캔이 스크레이프 주기보다 오래 걸림**: 의도된 현상입니다("측정 결과" 참고). `SCRAPE_INTERVAL`을 늘리거나 오브젝트 수를 줄여서 재현할 수 있습니다.
