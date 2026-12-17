# syntax=docker/dockerfile:1

FROM node:26-alpine AS assets
WORKDIR /app
COPY package.json package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY assets ./assets
COPY internal/http/templates ./internal/http/templates
RUN npm run build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/app ./cmd/app

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/app /app/app
COPY public/assets/fonts /app/public/assets/fonts
COPY --from=assets /app/public/assets/app.css /app/public/assets/app.css
COPY --from=assets /app/public/assets/app.js /app/public/assets/app.js
COPY db/migrations /app/db/migrations
COPY seed /app/seed
COPY internal/http/templates /app/internal/http/templates
EXPOSE 8080
CMD ["/app/app", "web"]
