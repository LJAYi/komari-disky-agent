FROM alpine:3.21

WORKDIR /app

# Docker buildx 会在构建时自动填充这些变量
ARG TARGETOS
ARG TARGETARCH

COPY komari-disky-agent-${TARGETOS}-${TARGETARCH} /app/komari-disky-agent

RUN chmod +x /app/komari-disky-agent

# Keep the upstream marker because host-monitoring virtualization detection
# relies on it; the Disky marker identifies this fork for self-update policy.
RUN touch /.komari-agent-container /.komari-disky-agent-container

ENTRYPOINT ["/app/komari-disky-agent"]
# 运行时请指定参数
# Please specify parameters at runtime.
# eg: docker run komari-disky-agent -e example.com -t token
CMD ["--help"]
