ARG BASE_IMAGE=ghcr.io/abihf/video-upscaler:base

FROM node:26-alpine AS dashboard-build
WORKDIR /web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS go-build
WORKDIR /go/src/github.com/abihf/video-upscaler
COPY go.mod go.sum ./

FROM go-build AS cli-build
RUN --mount=type=cache,target=/root/.cache/go-build \
  --mount=type=cache,target=/go/pkg \
  --mount=type=bind,target=. \
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v3 go build -v -o /video-upscaler .

FROM go-build AS worker-build
COPY . .
COPY --from=dashboard-build /web/dist ./web/dist
RUN --mount=type=cache,target=/root/.cache/go-build \
  --mount=type=cache,target=/go/pkg \
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v3 go build -tags release -v -o /video-upscaler-server ./cmd/video-upscaler-server

# ========================================================= #
# Alpine based cli tools
FROM alpine AS cli
COPY --link --from=cli-build /video-upscaler /usr/bin/video-upscaler
ENTRYPOINT [ "/usr/bin/video-upscaler" ]


# ========================================================= #
# full
FROM $BASE_IMAGE AS worker

ARG TINI_VERSION=v0.19.0
ADD --link --chmod=0755 https://github.com/krallin/tini/releases/download/${TINI_VERSION}/tini /tini
ENTRYPOINT ["/tini", "--"]

COPY --link script.py /upscale/
COPY --link --from=worker-build --chmod=0755 /video-upscaler-server /usr/bin/video-upscaler-server
CMD [ "/usr/bin/video-upscaler-server" ]
