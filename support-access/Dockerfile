# The helper that holds a support session open: an SSH server for support plus
# a tunnel client that connects OUT to the vendor's relay. It is started by the
# platform only while the client's admin has allowed support access, and it
# stops itself when the session's time is up.
FROM jpillora/chisel:1.12.0 AS chisel

FROM alpine:3.20
RUN apk add --no-cache openssh-server docker-cli docker-cli-compose curl
COPY --from=chisel /ko-app/chisel /usr/local/bin/chisel
COPY entrypoint.sh /entrypoint.sh
ENTRYPOINT ["/entrypoint.sh"]
