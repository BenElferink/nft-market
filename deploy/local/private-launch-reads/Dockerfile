# The local smoke helper substitutes only the verified cached image ID for FROM.
# No RUN, package download, registry resolution or application execution is needed.
FROM python:3.13-slim@sha256:57b29a7c050c4e679e4bea572e14b3965cf4b5839de2da49d55e49ffc4024f39
WORKDIR /app
COPY run-private-launch-reads.py /app/run-private-launch-reads.py
COPY capabilities.py /app/capabilities.py
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/python3", "-I", "-B", "-u", "/app/run-private-launch-reads.py"]
CMD ["--help"]
