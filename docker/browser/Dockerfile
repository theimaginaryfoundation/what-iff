# The shared browser's Chromium (docs/adr/0x066-shared-browser.md), for the compose
# profile "browser". It is reached only by the API, on a network of their own.
FROM debian:trixie-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        chromium ca-certificates curl socat tini util-linux \
        fonts-liberation fonts-noto-core fonts-noto-cjk fonts-noto-color-emoji \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --no-create-home --home-dir /tmp --uid 10001 browser

COPY start.sh /usr/local/bin/start-browser
# A Windows checkout may have given the script CRLF line ends.
RUN sed -i 's/\r$//' /usr/local/bin/start-browser && chmod 755 /usr/local/bin/start-browser

USER browser
ENV HOME=/tmp
EXPOSE 9222
HEALTHCHECK --interval=10s --timeout=3s --retries=6 \
    CMD curl -fsS -o /dev/null http://127.0.0.1:9222/json/version
ENTRYPOINT ["/usr/bin/tini", "-g", "--", "/usr/local/bin/start-browser"]
