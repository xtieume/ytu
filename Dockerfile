FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY internal ./internal
COPY static ./static
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/ytu .

FROM denoland/deno:bin AS deno

FROM python:3.13-slim-bookworm
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates ffmpeg \
    && rm -rf /var/lib/apt/lists/* \
    && pip install --no-cache-dir 'yt-dlp[default]'
COPY --from=deno /deno /usr/local/bin/deno
COPY --from=build /out/ytu /usr/local/bin/ytu

RUN groupadd --gid 10001 ytu \
    && useradd --uid 10001 --gid 10001 --home-dir /data ytu \
    && install -d -m 0755 -o ytu -g ytu /data /downloads
ENV HOME=/data
USER ytu
EXPOSE 8080
ENTRYPOINT ["ytu"]
CMD ["-no-browser", "-data-dir", "/data", "-output", "/downloads"]
