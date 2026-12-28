FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/server ./cmd/server

FROM alpine:3.20
# openssh and wireguard: running modules on a second server (see internal/link).
RUN apk add --no-cache docker-cli docker-cli-compose ca-certificates postgresql16-client \
    openssh-client openssh-keygen wireguard-tools iproute2
COPY --from=build /out/server /usr/local/bin/server
ENTRYPOINT ["server"]
