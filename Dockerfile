FROM golang:1.22-bookworm AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -o /stage ./cmd/stage

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /stage /stage
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/stage", "serve", "--foreground"]
