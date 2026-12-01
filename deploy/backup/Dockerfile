FROM cgr.dev/chainguard/minio:latest@sha256:59953701f8f8d0de81aab456f0b0b6c0a1804119415559bf7ede79d944108879 AS minio_cli

FROM alpine:3.21

RUN apk add --no-cache bash postgresql16-client coreutils tzdata busybox-extras && \
    mkdir -p /var/lib/backup-metrics

COPY --from=minio_cli /usr/bin/mc /usr/local/bin/mc

COPY scripts/backup-db.sh /usr/local/bin/backup-db.sh
COPY scripts/backup-minio.sh /usr/local/bin/backup-minio.sh
COPY deploy/backup/run-backup.sh /usr/local/bin/run-backup.sh
COPY deploy/backup/entrypoint.sh /usr/local/bin/entrypoint.sh
COPY deploy/backup/healthcheck.sh /usr/local/bin/healthcheck.sh

RUN chmod +x \
    /usr/local/bin/backup-db.sh \
    /usr/local/bin/backup-minio.sh \
    /usr/local/bin/run-backup.sh \
    /usr/local/bin/entrypoint.sh \
    /usr/local/bin/healthcheck.sh

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
