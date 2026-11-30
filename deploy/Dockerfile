FROM golang:1.26 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /mssg-relay ./cmd/mssg-relay

FROM gcr.io/distroless/static
COPY --from=build /mssg-relay /mssg-relay
VOLUME /data
EXPOSE 8443
ENTRYPOINT ["/mssg-relay", "-data", "/data", "-addr", ":8443"]
