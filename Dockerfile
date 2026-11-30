# syntax=docker/dockerfile:1

FROM golang:1.27.4-alpine AS build

WORKDIR /src
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown

COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X github.com/zaheercena/surgefront/internal/buildinfo.Version=${VERSION} -X github.com/zaheercena/surgefront/internal/buildinfo.Commit=${COMMIT} -X github.com/zaheercena/surgefront/internal/buildinfo.Date=${BUILD_DATE}" \
    -o /out/surgefront ./cmd/surgefront

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/surgefront /surgefront

USER nonroot:nonroot
EXPOSE 8080

LABEL org.opencontainers.image.title="SurgeFront" \
      org.opencontainers.image.description="Traffic orchestration infrastructure" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.source="https://github.com/zaheercena/surgefront" \
      org.opencontainers.image.url="https://surgefront.braneiq.com"

ENTRYPOINT ["/surgefront"]
CMD ["serve"]

HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=5 \
    CMD ["/surgefront", "health"]
