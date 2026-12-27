# The helper that updates the platform. It is started by the platform when an
# admin presses Update, runs outside the platform's own containers (which it
# restarts), and exits when done. It comes from the release being installed, so
# a release can improve how it is installed.
# A current Compose, close to the server's own: an older one would see the
# running containers as changed and recreate more than it needs to.
FROM docker:cli
RUN apk add --no-cache bash git su-exec
COPY update.sh /update.sh
ENTRYPOINT ["bash", "/update.sh"]
