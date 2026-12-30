# Development

## Local development

For interactive local development, use `make run` to build and run go-httpbin
or `make watch` to automatically re-build and re-run go-httpbin on every
change:

    make run
    make watch

By default, the server will listen on `http://127.0.0.1:8080`, but the host,
port, or any other [configuration option][config] may be overridden by
specifying the relevant environment variables:

    make run PORT=9999
    make run PORT=9999 MAX_DURATION=60s
    make watch HOST=0.0.0.0 PORT=8888

## Testing

Run `make test` to run unit tests, using `TEST_ARGS` to pass arguments through
to `go test`:

    make test
    make test TEST_ARGS="-v -race -run ^TestDelay"

### Integration tests

go-httpbin includes its own minimal WebSocket echo server implementation, and
we use the incredibly helpful [Autobahn Testsuite][] to ensure that the
implementation conforms to the spec.

These tests can be slow to run (~40 seconds on my machine), so they are not run
by default when using `make test`.

They are run automatically as part of our extended "CI" test suite, which is
run on every pull request:

    make testci

### WebSocket development

When working on the WebSocket implementation, it can also be useful to run
those integration tests directly, like so:

    make testautobahn

Use the `AUTOBAHN_CASES` var to run a specific subset of the Autobahn tests,
which may or may not include wildcards:

    make testautobahn AUTOBAHN_CASES=6.*
    make testautobahn AUTOBAHN_CASES=6.5.*
    make testautobahn AUTOBAHN_CASES=6.5.4


### Test coverage

We use [Codecov][] to measure and track test coverage as part of our continuous
integration test suite. While we strive for as much coverage as possible and
the Codecov CI check is configured with fairly strict requirements, 100% test
coverage is not an explicit goal or requirement for all contributions.

To view test coverage locally, use

    make testcover

which will run the full suite of unit and integration tests and pop open a web
browser to view coverage results.


## Linting and code style

Run `make lint` to run our suite of linters and formatters, which include
gofmt, [revive][], and [staticcheck][]:

    make lint


## Docker/OCI images

To build a docker image for local use:

    make image

> [!NOTE]
> Running plain old `docker build .` will not work, as the Dockerfile requires
> the go-httpbin binary to be built on the host. So building an image requires
> both Docker and a Go toolchain.

The image will target the host's architecture by default. Use `IMAGE_ARCH` to
override it:

    make image IMAGE_ARCH=amd64

By default, images will be tagged as `mccutchen/go-httpbin:${COMMIT}` with the
current HEAD commit hash.

Use `IMAGE_VERSION` to override the tag value

    make image IMAGE_VERSION=v1.2.3

or `IMAGE_TAG` to override the image name and version at once:

    make image IMAGE_TAG=my-org/my-fork:v1.2.3

Official release images use the same `Dockerfile`, but are built as part of the
[release process][] instead of via `make image`.


[config]: /README.md#configuration
[revive]: https://github.com/mgechev/revive
[staticcheck]: https://staticcheck.dev/
[Codecov]: https://app.codecov.io/gh/mccutchen/go-httpbin
[Autobahn Testsuite]: https://github.com/crossbario/autobahn-testsuite
[release process]: /RELEASING.md
