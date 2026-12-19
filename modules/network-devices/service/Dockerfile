FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/devices ./main.go

# One image, two jobs (see main.go): the web half, and the scanner, which
# needs arp-scan.
FROM alpine:3.20
RUN apk add --no-cache ca-certificates arp-scan
COPY --from=build /out/devices /usr/local/bin/devices
ENTRYPOINT ["devices"]
