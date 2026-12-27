# The model runner, without the graphics-card libraries: those are more than
# 4 GB and this product runs on ordinary office servers.
FROM ollama/ollama:0.40.17 AS full
RUN rm -rf /usr/lib/ollama/cuda_* /usr/lib/ollama/mlx_* /usr/lib/ollama/rocm* /usr/lib/ollama/vulkan /usr/lib/ollama/include

FROM ubuntu:24.04
COPY --from=full /etc/ssl/certs /etc/ssl/certs
COPY --from=full /usr/bin/ollama /usr/bin/ollama
COPY --from=full /usr/lib/ollama /usr/lib/ollama
ENTRYPOINT ["ollama"]
CMD ["serve"]
