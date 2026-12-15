FROM golang:1.26-alpine3.22@sha256:727cfc3c40be55cd1bc9a4a059406b28a059857e3be752aa9d09531e12c20c56 AS source
WORKDIR /src
# Go verifies the pinned upstream source against its checksum database.
RUN go mod download github.com/hacdias/webdav/v5@v5.15.0 && \
    cp -R /go/pkg/mod/github.com/hacdias/webdav/v5@v5.15.0/. . && \
    chmod -R u+w . && go mod download
ENV CGO_ENABLED=0
RUN go build ./lib
FROM source AS build
COPY uploads.patch .
COPY atomic.go lib/
RUN apk add --no-cache patch && patch -p0 < uploads.patch
# ITBox uses a single root. Exercise upstream permissions, locks and ranged writes.
RUN go test ./lib -skip MultiDirector && go build -o /out/webdav .
FROM scratch
COPY --from=build /out/webdav /bin/webdav
COPY --from=build /src/LICENSE /LICENSE
ENTRYPOINT ["/bin/webdav"]
