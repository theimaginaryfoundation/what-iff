# syntax=docker/dockerfile:1.7

FROM node:22 AS builder

WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci

COPY . ./

ARG API_URL=http://localhost:8080/api
ARG AUTH_MODE=local
ARG ENABLE_GALLERY_EXPRESSION_ASSIGNMENT=false
ARG JUPYTERLITE_URL=
ARG DIAGRAMS_URL=
ARG PREVIEW_URL=
ARG SHARE_URL=
# Build provenance written to /version.json (scripts/write-version.mjs).
# .git is dockerignored, so COMMIT must come from a build arg here — pass it
# as e.g. --build-arg COMMIT=$(git rev-parse HEAD). BUILT_AT must be RFC
# 3339 (e.g. 2026-08-21T00:00:00Z) if supplied. Its default is intentionally
# an empty string, not a placeholder like "unknown": write-version.mjs treats
# an empty/unset BUILT_AT as "generate a real timestamp", so an empty
# default here is what lets that fallback run when a pipeline doesn't supply
# one — don't change it to a non-empty placeholder, that would suppress the
# fallback the same way COMMIT's non-empty default suppresses gitHead().
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILT_AT=
ARG OVERLAY_COMMIT=

RUN sed -i "s|__API_URL__|${API_URL}|g" src/environments/environment.docker.ts && \
    sed -i "s|__AUTH_MODE__|${AUTH_MODE}|g" src/environments/environment.docker.ts && \
    sed -i "s|__ENABLE_GALLERY_EXPRESSION_ASSIGNMENT__|${ENABLE_GALLERY_EXPRESSION_ASSIGNMENT}|g" src/environments/environment.docker.ts && \
    sed -i "s|__JUPYTERLITE_URL__|${JUPYTERLITE_URL}|g" src/environments/environment.docker.ts && \
    sed -i "s|__DIAGRAMS_URL__|${DIAGRAMS_URL}|g" src/environments/environment.docker.ts && \
    sed -i "s|__PREVIEW_URL__|${PREVIEW_URL}|g" src/environments/environment.docker.ts && \
    sed -i "s|__SHARE_URL__|${SHARE_URL}|g" src/environments/environment.docker.ts && \
    sed -i "s|__PREVIEW_URL__|${PREVIEW_URL}|g" src/share/share-environment.docker.ts

# The share site (ADR 0x051 §5) is a static site of its own, on its own origin: built only for the
# `share` target (docker build --target share), so the app's image doesn't pay for it.
FROM builder AS share-builder
RUN npm run build:share:docker

FROM nginx:stable-alpine AS share
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY nginx-headers.share.conf /etc/nginx/security-headers.conf
# The web apps site is the only one the share site frames; none when it is not set.
ARG PREVIEW_URL=
RUN origin="$(printf '%s' "${PREVIEW_URL}" | sed -nE 's!^(https?://[^/?#]+).*!\1!p')" && \
    sed -i "s|__PREVIEW_ORIGIN__|${origin:-'none'}|" /etc/nginx/security-headers.conf
COPY --from=share-builder /app/dist/share/browser /usr/share/nginx/html
EXPOSE 80
CMD ["nginx", "-g", "daemon off;"]

FROM builder AS app-builder
# Build args are per stage: these are the builder's, again.
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILT_AT=
ARG OVERLAY_COMMIT=
RUN env VERSION="${VERSION}" COMMIT="${COMMIT}" BUILT_AT="${BUILT_AT}" OVERLAY_COMMIT="${OVERLAY_COMMIT}" npm run build:docker

FROM nginx:stable-alpine

COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY nginx-headers.conf /etc/nginx/security-headers.conf
COPY --from=app-builder /app/dist/what-iff/browser /usr/share/nginx/html

EXPOSE 80

CMD ["nginx", "-g", "daemon off;"]
