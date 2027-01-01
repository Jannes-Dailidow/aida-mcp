FROM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /aida-mcp ./cmd/aida-mcp

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /aida-mcp /aida-mcp
ENV LISTEN_ADDR=:8080
EXPOSE 8080
ENTRYPOINT ["/aida-mcp"]
