FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/tasks ./main.go

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=build /out/tasks .usr/local/bin/tasks
ENTRYPOINT ["tasks"]
