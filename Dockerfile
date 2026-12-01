# syntax = docker/dockerfile:1.3
FROM harbor.corp.rs.com/opsgroup/golang:1.26 AS build

WORKDIR /go/src/github.com/mccutchen/go-httpbin

COPY . .

RUN --mount=type=cache,id=gobuild,target=/root/.cache/go-build \
    make build buildtests

FROM harbor.corp.rs.com/opsgroup/gcr.io/distroless/static:nonroot

COPY --from=build /go/src/github.com/mccutchen/go-httpbin/dist/go-httpbin* /bin/

EXPOSE 8080

CMD ["/bin/go-httpbin"]
