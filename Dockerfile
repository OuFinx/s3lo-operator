FROM gcr.io/distroless/static:nonroot
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/s3lo-proxy /usr/local/bin/s3lo-proxy
ENTRYPOINT ["s3lo-proxy"]
