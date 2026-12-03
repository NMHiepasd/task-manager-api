# Kế hoạch v1.2.2: Production hardening

Nguồn: review v1.2.1 (89/100). Mục tiêu: đưa dự án từ release candidate lên mức triển khai production cho quy mô nhỏ (một node): hàng đợi bền, backup có bằng chứng restore, giám sát và cảnh báo, hardening container. Không kèm thời gian dự kiến.

## Quy ước chung (giữ như các kế hoạch trước)

- Không đọc hay sửa file sinh tự động (`internal/repository/*.sql.go`, `docs/swagger/*`): sửa nguồn rồi chạy `make sqlc` / `make swagger`
- Viết test tái hiện trước, sửa sau (đỏ rồi xanh)
- Chạm tối đa khoảng 8 file; vượt thì dừng, báo cáo và đề xuất tách task
- Thêm biến env thì cập nhật cùng lúc `.env.example`, `docker-compose.prod.yml` và bảng env trong README
- Trước khi commit: `make lint` và `go test -race -short ./...`; task có SQL thì thêm `make test-integration`
- Việc cần môi trường thật (docker compose, restore, alert, nhiều container): agent chỉ viết script và tài liệu, ghi rõ trong báo cáo; người dùng tự chạy và dán kết quả vào docs
- Không dời hay xóa tag đã phát hành
- Cuối task: tick checklist trong tài liệu này, commit theo Conventional Commits

Mẫu prompt:

```
Đọc docs/improvement-plan-v1.2.2.md. Chỉ thực hiện Task V1, không làm task khác.
Chỉ chạm các file liệt kê trong task. Viết test tái hiện trước khi sửa.
Chạy lệnh kiểm tra, tick checklist, commit rồi báo cáo: file đã đổi, kết quả test, việc cần người dùng tự kiểm tra.
```

## Thứ tự và phụ thuộc

- V1 làm đầu tiên (lỗi chặn production)
- V1 → V2; V3 độc lập
- W1 → W2 → W3 → W4 → W5
- X1 → X2 → X3; X4 làm trước X3; X5 sau X1; X6 độc lập
- Y1 → Y2 → Y3 (chạy lại smoke bước 11 và webhook egress sau Y3)
- Z độc lập; O là tùy chọn (khi có người dùng thật)
- K làm cuối cùng

## Giai đoạn V: Độ bền hàng đợi và Redis (ưu tiên cao)

### V1. Sửa cấu hình Redis prod

**Mục tiêu:** hàng đợi Asynq không bị evict và sống sót khi Redis khởi động lại.

**File:** `docker-compose.prod.yml`, `docker-compose.yml`, `scripts/smoke-prod.sh`, `scripts/smoke-prod.ps1`, `README.md`.

- [x] Đổi `--maxmemory-policy` từ `allkeys-lru` thành `noeviction`; thêm `--appendonly yes --appendfsync everysec`
- [x] Dùng biến `REDIS_MAXMEMORY` (mặc định 256mb) thay cho giá trị cố định
- [x] Smoke: kiểm tra `CONFIG GET maxmemory-policy` bằng `noeviction` và `CONFIG GET appendonly` bằng `yes`
- [x] README ghi lý do (Asynq yêu cầu `noeviction`)

**Xong khi:** người dùng chạy smoke và hai kiểm tra mới PASS.

### V2. Tách Redis cache và Redis queue

**Mục tiêu:** cache được phép evict, hàng đợi thì không. (Lưu ý giữ phạm vi gọn trong ~8 file; nếu kèm sửa smoke vượt ngưỡng thì báo cáo tách phần smoke).

**File:** `internal/config/config.go`, `cmd/api/main.go`, phần khởi tạo Redis trong `internal/platform/`, `docker-compose.prod.yml`, `.env.example`, `scripts/smoke-prod.sh`, `scripts/smoke-prod.ps1`, `README.md`.

- [x] Env `CACHE_REDIS_URL` (mặc định bằng `REDIS_URL` để tương thích ngược); cache và rate limiter dùng `CACHE_REDIS_URL`; Asynq (client, server, scheduler) dùng `REDIS_URL`
- [x] Compose prod: tách `redis` thành `redis-queue` (noeviction, AOF, volume, `REDIS_QUEUE_MAXMEMORY`) và `redis-cache` (allkeys-lru, không persistence, `REDIS_CACHE_MAXMEMORY`), mật khẩu riêng; cập nhật `depends_on` và smoke scripts theo tên service mới
- [x] `Validate`: production yêu cầu hai URL khác nhau, trừ khi đặt `ALLOW_SHARED_REDIS=true`
- [x] Test config; kiểm tra cache vẫn fail-open khi `redis-cache` mất kết nối

**Xong khi:** test xanh, compose prod chạy hai Redis (người dùng xác nhận).

### V3. Retention cho dedupe webhook và ngữ nghĩa giao

**File:** `internal/worker/distributor.go`, test integration, `docs/adr/0020-transactional-outbox-pattern.md`, `docs/webhooks.md`.

- [x] Thêm `asynq.Retention(6h)` cho task webhook để `TaskID` còn chặn trùng sau khi task hoàn thành
- [x] Test integration (Redis thật): enqueue cùng ID sau khi task hoàn thành trả `ErrTaskIDConflict`
- [x] Sửa ADR-0020 và docs: giao at-least-once với `X-Webhook-Id` ổn định, bỏ mọi chỗ ghi exactly once

**Xong khi:** test xanh, tài liệu thống nhất.

## Giai đoạn W: Backup và restore có bằng chứng (ưu tiên cao)

### W1. Chuẩn hóa backup Postgres

**File:** `scripts/backup-db.sh`, `docs/runbooks/backup-restore.md`.

- [x] `pg_dump -Fc`, tên file có timestamp, sinh checksum SHA-256, giữ N bản gần nhất (`BACKUP_RETENTION_COUNT`), thoát mã lỗi khác 0 khi thất bại
- [x] Hỗ trợ chạy trực tiếp qua mạng (`DB_HOST`, `DB_PORT`, `PGPASSWORD`/`.pgpass`) để service `backup` ở W4 không cần mount Docker socket (có thể giữ mode `docker exec` khi chạy thủ công từ host)
- [x] Cờ `--dry-run`, đọc cấu hình từ env, không in mật khẩu ra log
- [x] Qua `shellcheck` không cảnh báo

**Xong khi:** người dùng chạy script và có file dump cùng checksum.

### W2. Backup MinIO (file đính kèm)

**File:** `scripts/backup-minio.sh`, `docker-compose.prod.yml` (service công cụ nếu cần), `docs/runbooks/backup-restore.md`.

- [x] Dùng `mc mirror` (hoặc snapshot volume) sao lưu bucket attachment ra thư mục backup, có retention
- [x] Ghi rõ trong runbook: dump DB và bản sao MinIO phải lấy gần cùng thời điểm
- [x] `shellcheck` sạch

**Xong khi:** script chạy được trên stack prod (người dùng xác nhận).

### W3. Restore drill

**File:** `scripts/restore-drill.sh`, `docs/runbooks/restore-drill-log.md`.

- [x] Script dựng Postgres tạm, restore bản dump mới nhất, kiểm tra phiên bản migration, đếm bản ghi các bảng chính, chạy vài truy vấn toàn vẹn (khóa ngoại, `users`, `tasks`), rồi dọn dẹp
- [x] In kết quả PASS hoặc FAIL kèm thời gian restore (số liệu cho RTO)
- [x] Người dùng chạy và dán kết quả vào `restore-drill-log.md` (ngày, commit, kích thước dump, thời gian)

**Xong khi:** có một lần restore thật được ghi lại.

### W4. Lịch backup tự động và cảnh báo backup cũ

**File:** `docker-compose.prod.yml`, `deploy/backup/` (Dockerfile + entrypoint/crontab), `scripts/backup-db.sh`, `.env.example`, `README.md`.

- [x] Service `backup` dùng `deploy/backup/Dockerfile` cài `postgresql16-client` (khớp Postgres 16) và `mc`, chạy theo lịch (`BACKUP_CRON`), gọi script W1 và W2 qua mạng nội bộ (không mount Docker socket)
- [x] Ghi file marker `last_success` sau mỗi lần thành công; healthcheck của service thất bại nếu marker cũ hơn `BACKUP_MAX_AGE_HOURS`
- [x] Volume backup tách khỏi volume dữ liệu; hướng dẫn đồng bộ ra ngoài máy (rclone hoặc rsync) ghi trong runbook

**Xong khi:** người dùng thấy backup tự chạy và healthcheck chuyển unhealthy khi dừng lịch.

### W5. ADR chính sách backup và khôi phục

**File:** `docs/adr/0024-backup-and-recovery-policy.md`, `README.md`.

- [x] Mục tiêu RPO và RTO, cái gì được sao lưu (Postgres, MinIO) và tần suất
- [x] Khóa mã hóa webhook (`WEBHOOK_ENCRYPTION_KEYS`) và JWT secret phải được lưu riêng, an toàn; thiếu khóa thì secret webhook không khôi phục được
- [x] Quy trình khôi phục thảm họa theo từng bước, link tới runbook

**Xong khi:** chỉ có tài liệu, README có link.

## Giai đoạn X: Giám sát, cảnh báo và log cho prod

### X1. Overlay giám sát cho prod

**File:** `docker-compose.monitoring.yml`, `deploy/prometheus/prometheus.prod.yml`, `README.md`.

- [x] Overlay thêm Prometheus và Alertmanager chạy cùng mạng với API, scrape `api:8080/metrics` nội bộ (Caddy vẫn chặn công khai)
- [x] Không publish cổng ra host; image ghim digest; volume dữ liệu
- [x] Cách chạy: `docker compose -f docker-compose.prod.yml -f docker-compose.monitoring.yml up -d`

**Xong khi:** người dùng thấy target `api` ở trạng thái UP.

### X2. Grafana có kiểm soát truy cập

**File:** `docker-compose.monitoring.yml`, `deploy/caddy/Caddyfile`, `deploy/grafana/provisioning/`, `.env.example`.

- [x] Thêm Grafana với provisioning dashboard và datasource có sẵn trong `deploy/grafana/provisioning/`; mật khẩu admin bắt buộc từ env
- [x] Truy cập qua Caddy với basic auth hoặc chỉ bind `127.0.0.1`; ghi chọn lựa vào README
- [x] Smoke: Grafana không truy cập được công khai khi chưa xác thực

**Xong khi:** người dùng xác nhận.

### X3. Exporter và luật cảnh báo

**File:** `docker-compose.monitoring.yml`, `deploy/prometheus/alerts.yml`, `deploy/prometheus/prometheus.prod.yml`, `deploy/grafana/provisioning/dashboards/task-manager-overview.json`.

- [x] Thêm `redis_exporter` (cả `redis-queue` và `redis-cache`) và `postgres_exporter`
- [x] Luật: Redis `evicted_keys` tăng ở `redis-queue`, Redis bộ nhớ trên 80%, độ trễ hàng đợi Asynq, kết nối Postgres gần cạn, backup cũ hơn ngưỡng, API down; rà lại label/job trong `alerts.yml` và dashboard Grafana sẵn có cho khớp prod
- [x] Đánh giá luật mỗi 15 đến 30 giây (không dày hơn); `promtool check rules` sạch

**Xong khi:** `promtool` sạch, người dùng thấy luật được nạp.

### X4. Metric cho outbox

**File:** `internal/worker/outbox_relay.go`, `internal/platform/metrics` (hoặc nơi khai báo metric), `deploy/prometheus/alerts.yml`, test.

- [x] Gauge `outbox_pending_events`, `outbox_failed_events`, `outbox_oldest_pending_age_seconds` cập nhật mỗi lượt poll
- [x] Luật cảnh báo khi tuổi sự kiện cũ nhất vượt ngưỡng hoặc `failed` tăng
- [x] Test unit cho phần cập nhật gauge

**Xong khi:** test xanh, metric xuất hiện ở `/metrics`.

### X5. Kênh nhận cảnh báo thật

**File:** `deploy/alertmanager/alertmanager.yml`, `docker-compose.monitoring.yml`, `.env.example`, `docs/runbooks/alerts.md`.

- [x] Cấu hình receiver thật (email, Slack hoặc Telegram) dựa trên `deploy/alertmanager/alertmanager.yml`; secret đọc từ file (`*_file`) hoặc Docker secret, không viết thẳng vào YAML
- [x] Runbook cho từng alert: ý nghĩa, cách kiểm tra, cách xử lý
- [ ] Người dùng gây một cảnh báo thử (dừng API) và xác nhận nhận được thông báo

**Xong khi:** có bằng chứng nhận cảnh báo thật, ghi vào runbook.

### X6. Giới hạn log container

**File:** `docker-compose.prod.yml`, `README.md`.

- [x] Dùng một khối `x-logging` (json-file, `max-size`, `max-file`) áp cho mọi service
- [x] Ghi chú cách đưa log ra hệ thống tập trung (Loki hoặc ELK) cho giai đoạn sau

**Xong khi:** `docker compose config` hiển thị cấu hình logging ở mọi service.

## Giai đoạn Y: Hardening compose prod

### Y1. Giới hạn tài nguyên

**File:** `docker-compose.prod.yml`, `.env.example`, `README.md`.

- [x] Đặt `mem_limit` và `cpus` cho api, db, redis-queue, redis-cache, minio, caddy; giá trị mặc định có thể ghi đè bằng biến env
- [x] Kiểm tra `REDIS_QUEUE_MAXMEMORY` và `REDIS_CACHE_MAXMEMORY` nhỏ hơn giới hạn bộ nhớ container tương ứng
- [x] Ghi bảng kích thước đề xuất trong README

**Xong khi:** `docker stats` hiển thị giới hạn đúng (người dùng xác nhận).

### Y2. Hardening container

**File:** `docker-compose.prod.yml`, `Dockerfile` (nếu cần), smoke scripts.

- [ ] `security_opt: no-new-privileges:true` cho mọi service; api thêm `read_only: true`, `tmpfs: ["/tmp:rw,noexec,nosuid,nodev,size=64m"]`, `cap_drop: [ALL]`
- [ ] Caddy chỉ giữ cap cần thiết (`NET_BIND_SERVICE`)
- [ ] Smoke: ghi vào file hệ thống của api bị từ chối; api vẫn chạy bình thường (upload, webhook, migrate)

**Xong khi:** smoke đầy đủ vẫn PASS.

### Y3. Phân tách mạng

**Lưu ý:** Caddy có IP tĩnh `172.28.0.2` và `TRUSTED_PROXIES` phụ thuộc vào đó, phải giữ nguyên.

**File:** `docker-compose.prod.yml`, `README.md`, smoke scripts.

- [ ] Chỉ Caddy publish cổng 80 và 443; db, redis-queue, redis-cache, minio không publish cổng ra host
- [ ] Tách mạng `frontend` (Caddy và api) và `backend` (`internal: true`, gồm api, db, redis-queue, redis-cache, minio); chỉ `api` có egress qua `frontend` để gọi webhook
- [ ] Chạy lại smoke bước cách ly rate limit theo IP và kiểm tra gọi webhook ra ngoài sau khi đổi mạng

**Xong khi:** smoke bước 11 và kiểm tra egress webhook PASS, người dùng xác nhận.

## Giai đoạn Z: Bảo mật và dọn tồn đọng

### Z1. Xử lý bản v1.2.0

**File:** `CHANGELOG.md`, `README.md`, `docs/RELEASE_NOTES_v1.2.1.md`.

- [ ] Sửa ghi chú trong CHANGELOG: tag `v1.2.0` tồn tại nhưng đã bị thay thế bởi `v1.2.1` do lỗi đã biết, nêu rõ các lỗi
- [ ] Người dùng kiểm tra GHCR: đánh dấu GitHub Release `v1.2.0` là deprecated hoặc pre-release, và xóa image `1.2.0` nếu chắc chắn chưa ai dùng
- [ ] Không xóa hay dời tag `v1.2.0`

**Xong khi:** tài liệu không còn mâu thuẫn với trạng thái tag.

### Z2. Kiểm tra role admin từ DB

**File:** `internal/transport/http/middleware/` (middleware mới), `internal/transport/http/router.go`, test.

- [ ] Với nhóm route `/admin`, chạy sau middleware xác thực JWT để đọc role và trạng thái tài khoản hiện tại từ DB (không tin claim trong JWT)
- [ ] Test: admin vừa bị hạ role hoặc vô hiệu hóa bị từ chối (403/401) ngay, không đợi access token hết hạn

**Xong khi:** test xanh, route khác không bị ảnh hưởng hiệu năng.

### Z3. Sửa lệch tài liệu và smoke bước admin unlock

**File:** `CHANGELOG.md`, `scripts/smoke-prod.sh`, `scripts/smoke-prod.ps1`, `docs/smoke-test.md`.

- [ ] CHANGELOG: sửa `processing_started_at` thành `locked_at`
- [ ] Smoke bước khóa tài khoản tự tạo admin (qua CLI `create-admin` trong container), lấy token, và xác minh unlock thay vì chỉ cảnh báo thiếu `ADMIN_TOKEN`

**Xong khi:** smoke chạy đầy đủ không cần đặt biến thủ công.

## Giai đoạn O: Quyền riêng tư (tùy chọn, khi có người dùng thật)

### O1. ADR lưu giữ dữ liệu

**File:** `docs/adr/0025-data-retention-and-account-deletion.md`.

- [ ] Thời hạn lưu cho outbox đã publish, deliveries, audit log, refresh token, task xóa mềm
- [ ] Quy tắc xóa tài khoản: dữ liệu nào xóa, dữ liệu nào ẩn danh hóa

**Xong khi:** chỉ có ADR.

### O2. Xóa tài khoản

**File:** `queries/users.sql`, `internal/service/`, handler, router, test integration.

- [ ] `DELETE /api/v1/me` (yêu cầu nhập lại mật khẩu): ẩn danh hóa user, thu hồi token, vô hiệu webhook, đưa job dọn attachment vào hàng đợi
- [ ] Test: dữ liệu cá nhân bị xóa, bản ghi dùng chung không vỡ khóa ngoại

**Xong khi:** test integration xanh.

### O3. Xuất dữ liệu cá nhân

**File:** `internal/service/`, handler, router, test.

- [ ] `GET /api/v1/me/export` trả JSON gồm hồ sơ, project, task, comment của người dùng; không gồm dữ liệu của người khác
- [ ] Giới hạn tần suất gọi; test quyền

**Xong khi:** test xanh, swagger cập nhật.

## Giai đoạn K: Bằng chứng và phát hành v1.2.2

### K1. Đo lại hiệu năng

**File:** `docs/performance.md`, `scripts/k6/`.

- [ ] Người dùng chạy lại k6 (login, list task, tạo task) trên commit candidate, so sánh với số liệu v1.1.x
- [ ] Ghi p95, RPS, tỉ lệ lỗi và nhận xét về tác động của relay, lockout, RBAC

**Xong khi:** có bảng so sánh gắn với commit.

### K2. Quét bảo mật cho bản candidate

**File:** `docs/security.md`.

- [ ] Người dùng chạy govulncheck, gosec, trivy (trên image candidate), gitleaks; cập nhật bảng (công cụ, phiên bản, ngày, commit, số cảnh báo)
- [ ] Giữ bản ghi cũ dưới mục Lịch sử

**Xong khi:** bảng ghi đúng commit và image của bản phát hành.

### K3. Smoke test mở rộng

**File:** `scripts/smoke-prod.sh`, `scripts/smoke-prod.ps1`, `docs/smoke-test.md`.

- [ ] Thêm bước: chính sách Redis và AOF, restore drill, Prometheus có target UP và một alert chuyển pending khi dừng API, kiểm tra container read-only
- [ ] Người dùng chạy trên commit candidate, dán kết quả; giữ lịch sử

**Xong khi:** tất cả bước PASS theo commit thật.

### K4. Checklist production và phát hành

**File:** `docs/production-readiness.md`, `CHANGELOG.md`, `docs/RELEASE_NOTES_v1.2.2.md`, `README.md`.

- [ ] Tạo checklist sẵn sàng production, mỗi mục có link bằng chứng (smoke, restore drill, scan, alert thử)
- [ ] CHANGELOG và release notes v1.2.2
- [ ] README: chỉ ghi mô tả production-ready cho triển khai một node khi checklist đã tick đủ, kèm giới hạn đã biết (không HA)
- [ ] Agent chỉ chuẩn bị; người dùng tự tag `v1.2.2` sau khi CI xanh và smoke đạt, kiểm tra image `1.2.2` kéo về được, rồi tạo GitHub Release

**Xong khi:** README khớp với checklist, không dời tag cũ.

## Định nghĩa hoàn thành v1.2.2

- [ ] Redis queue dùng `noeviction` và AOF, cache tách riêng, webhook retention 6h và tài liệu thống nhất at-least-once, có smoke kiểm tra
- [ ] Backup Postgres và MinIO chạy tự động (không mount Docker socket), có ít nhất một lần restore drill được ghi lại
- [ ] Giám sát prod chạy (Prometheus, Alertmanager, Grafana), cảnh báo thử đã đến kênh thật
- [ ] Compose prod có giới hạn tài nguyên, hardening container, phân tách mạng frontend/backend, log có giới hạn, chỉ Caddy mở cổng
- [ ] Admin hạ quyền có hiệu lực ngay, smoke admin unlock tự động, tài liệu v1.2.0 nhất quán
- [ ] Bảng quét bảo mật, smoke test và k6 đều gắn với commit của bản phát hành
- [ ] CI xanh trên tag `v1.2.2`, image `1.2.2` có trên GHCR

## Ngoài phạm vi (để sau)

- Postgres sao chép và tự chuyển đổi dự phòng, Redis Sentinel hoặc Cluster, MinIO phân tán
- Kubernetes, tự động mở rộng ngang
- Tập trung log (Loki hoặc ELK) và tracing production đầy đủ
- Tích hợp KMS cho khóa mã hóa, MFA và CAPTCHA
- Sao lưu ngoài máy tự động có mã hóa phía client
