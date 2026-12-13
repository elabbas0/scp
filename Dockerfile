FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /scpwiki ./cmd/scpwiki

FROM gcr.io/distroless/static-debian12
COPY --from=build /scpwiki /scpwiki
ENV SCP_DB=/data/scp.db SCP_ADDR=:8080
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/scpwiki"]
CMD ["serve"]
