# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.23-alpine AS build
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/liteprobe .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /out/liteprobe /usr/local/bin/liteprobe
VOLUME /data
EXPOSE 8090
ENTRYPOINT ["liteprobe"]
CMD ["server", "--listen", "0.0.0.0:8090", "--data", "/data"]
