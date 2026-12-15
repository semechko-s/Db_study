FROM golang:1.24.4-bookworm AS build
WORKDIR /src/mongo_db
COPY interface/go.mod interface/go.sum ../interface/
COPY mongo_db/go.mod mongo_db/go.sum ./
RUN go mod download
COPY mongo_db/*.go ./
COPY interface/ ../interface/
RUN CGO_ENABLED=0 go build -trimpath -o /service-center .

FROM debian:bookworm-slim
WORKDIR /app/mongo_db
COPY --from=build /service-center /usr/local/bin/service-center
COPY api/openapi.yaml /app/api/openapi.yaml
ENTRYPOINT ["/usr/local/bin/service-center"]
