# The image of the jobs of an attachment (platform/attachment/): a shell and kubectl. A job has
# no outbound network, and neither has a build: scripts/platform.sh gives it the kubectl of mise.toml.
ARG ALPINE_VERSION
FROM alpine:${ALPINE_VERSION}
COPY kubectl /usr/local/bin/kubectl
