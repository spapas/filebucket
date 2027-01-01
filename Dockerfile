# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/filebucket . \
 && mkdir -p /out/data /out/tmp

FROM scratch
COPY --from=build /out/filebucket /filebucket
# Pre-create the data dir owned by the runtime uid so the image works
# without a bind mount too.
COPY --from=build --chown=65532:65532 /out/data /data
# Scratch dir for ZIP downloads (os.CreateTemp/TMPDIR); writable by uid 65532
# so downloads work even when the bucket volume is mounted read-only.
COPY --from=build --chown=65532:65532 /out/tmp /tmp
ENV BUCKET_ROOT=/data BUCKET_ADDR=:8080 BUCKET_MAX_MB=1024 TMPDIR=/tmp
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/filebucket"]
