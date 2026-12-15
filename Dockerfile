# syntax=docker/dockerfile:1

FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN mkdir -p ../internal/web/dist && npm run build

FROM golang:1.26-alpine AS build
ARG VERSION=dev
ARG COMMIT=
ARG BUILD_TIME=
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=web /src/internal/web/dist/ internal/web/dist/
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/clbi/tootithr/internal/buildinfo.Version=${VERSION} -X github.com/clbi/tootithr/internal/buildinfo.Commit=${COMMIT} -X github.com/clbi/tootithr/internal/buildinfo.BuildTime=${BUILD_TIME}" \
    -o /out/tootithr ./cmd/tootithr

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/tootithr /tootithr
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/tootithr"]
CMD ["serve"]
