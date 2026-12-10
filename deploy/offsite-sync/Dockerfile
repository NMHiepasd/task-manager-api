FROM alpine:3.21

RUN apk add --no-cache bash coreutils tzdata busybox-extras ca-certificates rclone && \
    mkdir -p /var/lib/offsite-metrics /etc/rclone

COPY deploy/offsite-sync/sync.sh /usr/local/bin/sync.sh
COPY deploy/offsite-sync/prune-remote.sh /usr/local/bin/prune-remote.sh
COPY deploy/offsite-sync/entrypoint.sh /usr/local/bin/entrypoint.sh
COPY deploy/offsite-sync/healthcheck.sh /usr/local/bin/healthcheck.sh

RUN chmod +x \
    /usr/local/bin/sync.sh \
    /usr/local/bin/prune-remote.sh \
    /usr/local/bin/entrypoint.sh \
    /usr/local/bin/healthcheck.sh

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
