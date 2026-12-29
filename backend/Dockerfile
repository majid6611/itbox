FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/server ./cmd/server

# Alpine 3.22 has current time zone data (3.20 and the copy built into the
# program still move Alberta's clocks back in winter) and packages
# postgresql16-client, the version of our database.
FROM alpine:3.22
# openssh and wireguard: running modules on a second server (see internal/link).
RUN apk add --no-cache tzdata docker-cli docker-cli-compose ca-certificates postgresql16-client \
    openssh-client openssh-keygen wireguard-tools iproute2
COPY --from=build /out/server /usr/local/bin/server
ENTRYPOINT ["server"]
