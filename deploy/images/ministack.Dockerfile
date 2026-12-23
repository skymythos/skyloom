FROM ghcr.io/ministackorg/ministack:1.4.3@sha256:22a278f078f5f88b3437abd1a4daea101bbb1b3d5d7e35353c39029a6ade09e0

ARG FUSION_SOURCE_DIGEST
LABEL io.fusion.ministack-fix="empty-bucket-recovery-v1" \
      io.fusion.image-role="ministack" \
      io.fusion.source-digest="${FUSION_SOURCE_DIGEST}"

COPY ministack/apply-empty-bucket-fix.py /tmp/apply-empty-bucket-fix.py
RUN python /tmp/apply-empty-bucket-fix.py /opt/ministack/ministack/services/s3.py \
    && rm /tmp/apply-empty-bucket-fix.py
