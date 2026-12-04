# Two or more command-line softphones (baresip) driven by scenario.py.
FROM debian:bookworm-slim
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends \
      baresip baresip-core sox ca-certificates python3 >/dev/null \
    && rm -rf /var/lib/apt/lists/*
COPY phones.py scenario.py /test/
ENTRYPOINT ["python3", "/test/scenario.py"]
