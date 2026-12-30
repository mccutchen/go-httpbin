# This Dockerfile packages prebuilt linux binaries into minimal OCI images. It
# does not compile anything itself, so a plain `docker build .` from the root of
# the repo will not work.
#
# It is used in two ways:
#
# - Official multi-arch release images are built by goreleaser, via its
#   dockers_v2 pipeline (see .goreleaser.yaml)
#
# - Local images are built via `make image`
#
# In both cases, the binaries are first cross-compiled on the host machine and
# placed in a dedicated build context laid out by platform, matching the
# [goreleaser docker build context][1]:
#
#   linux/amd64/go-httpbin
#   linux/arm64/go-httpbin
#
# [1]: https://goreleaser.com/customization/package/dockers_v2/#the-docker-build-context
FROM gcr.io/distroless/static:nonroot
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/go-httpbin /usr/bin/
EXPOSE 8080
ENTRYPOINT ["/usr/bin/go-httpbin"]
