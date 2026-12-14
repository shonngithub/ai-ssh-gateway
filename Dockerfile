FROM node:22-alpine AS web
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
ARG GOPROXY=https://proxy.golang.org,direct
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /out/asg-server ./cmd/server

FROM scratch
COPY --from=build /out/asg-server /asg-server
COPY --from=web /src/cmd/desktop/web /www
USER 65532:65532
ENV ASG_LISTEN=0.0.0.0:18822 ASG_DATA_DIR=/data ASG_WEB_DIR=/www
EXPOSE 18822
ENTRYPOINT ["/asg-server"]
