FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /app ./cmd/server

FROM alpine:3.21
RUN adduser -D -u 10001 app
COPY --from=build /app /usr/local/bin/app
USER app
EXPOSE 8080
ENTRYPOINT ["app"]
