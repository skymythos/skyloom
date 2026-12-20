FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e

COPY gvisor/ /payload/gvisor/
COPY gvisor-node-install.sh /usr/local/bin/gvisor-node-install.sh
RUN chmod -R a+rX /payload/gvisor && \
    chmod 0755 /usr/local/bin/gvisor-node-install.sh /payload/gvisor/runsc /payload/gvisor/containerd-shim-runsc-v1

ENTRYPOINT ["/usr/local/bin/gvisor-node-install.sh"]
CMD ["pause"]
