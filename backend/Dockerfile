FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/api-server ./cmd/api-server && CGO_ENABLED=0 go build -o /out/worker ./cmd/worker \
 && CGO_ENABLED=0 go build -o /out/iot-collector ./cmd/iot-collector

FROM alpine:3.20
RUN apk add --no-cache tzdata ca-certificates
COPY --from=build /out/ /usr/local/bin/
COPY migrations /migrations
ENV TZ=Asia/Shanghai
EXPOSE 8000
CMD ["api-server"]
