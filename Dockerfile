FROM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/sol \
    && cp /usr/local/go/LICENSE /out/Go-LICENSE.txt

FROM scratch
COPY --from=build /out/sol /
COPY --from=build /out/Go-LICENSE.txt /licenses/Go-LICENSE.txt
COPY LICENSE THIRD_PARTY_NOTICES.md /licenses/
USER 10001:10001
EXPOSE 40800-40817/tcp 40900/tcp 40910/tcp 40901/udp 40911/udp 41000-41199/udp
ENTRYPOINT ["/sol"]
