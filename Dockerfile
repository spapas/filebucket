# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/filebucket .

FROM scratch
COPY --from=build /out/filebucket /filebucket
ENV BUCKET_ROOT=/data BUCKET_ADDR=:8080 BUCKET_MAX_MB=1024
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/filebucket"]
