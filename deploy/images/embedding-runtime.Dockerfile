FROM ubuntu:24.04@sha256:33ceb71981b602c1a7443a53469e4dba065f7503eab3078a2d7a57a2ab987517

ARG LLAMA_RELEASE=b10621
ARG LLAMA_ASSET_SHA256

COPY llama.tar.gz /tmp/llama.tar.gz

RUN sed -i 's/^Components:.*/Components: main/' /etc/apt/sources.list.d/ubuntu.sources \
    && apt-get update \
    && apt-get install -y --no-install-recommends libgomp1 \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /opt/llama \
    && tar -xzf /tmp/llama.tar.gz -C /opt/llama --strip-components=1 \
    && test -x /opt/llama/llama-server \
    && unlink /tmp/llama.tar.gz

ENV LD_LIBRARY_PATH=/opt/llama
LABEL org.opencontainers.image.source="https://github.com/ggml-org/llama.cpp" \
      ai.fusion.embedding-backend="bge-m3" \
      ai.fusion.embedding-dimension="1024" \
      ai.fusion.llama.release="${LLAMA_RELEASE}" \
      ai.fusion.llama.asset-sha256="${LLAMA_ASSET_SHA256}"
WORKDIR /opt/llama
USER 65532:65532
ENTRYPOINT ["/opt/llama/llama-server"]
