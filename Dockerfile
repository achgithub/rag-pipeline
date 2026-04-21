FROM golang:1.25-alpine AS build

RUN apk add --no-cache git

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go build -o /rag-mcp ./mcp/server

# ── runtime ──────────────────────────────────────────────────────────────────
FROM alpine:3.19

RUN apk add --no-cache git ca-certificates

COPY --from=build /rag-mcp /usr/local/bin/rag-mcp

# /repos is where Mac local paths are mounted
VOLUME ["/repos"]

CMD ["rag-mcp"]
