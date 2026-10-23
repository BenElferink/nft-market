# Official multi-platform Python 3.13.17 slim-trixie index, pinned by digest.
FROM python:3.13-slim@sha256:57b29a7c050c4e679e4bea572e14b3965cf4b5839de2da49d55e49ffc4024f39
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
WORKDIR /app
COPY --chown=65532:65532 deploy/gke/tools/registry_retention.py /app/registry_retention.py
USER 65532:65532
ENTRYPOINT ["python3", "/app/registry_retention.py"]
