# The image of a2p in the cluster (platform/a2p-server/): the server, what renews its token, and the public authorities
# with which the profiles of agents are checked. No shell. Built by scripts/platform.sh.
ARG ALPINE_VERSION
FROM alpine:${ALPINE_VERSION} AS alpine
FROM scratch
COPY --from=alpine /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY a2p a2p-renew /usr/local/bin/
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/a2p"]
