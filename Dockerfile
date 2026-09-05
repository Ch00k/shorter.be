FROM golang:1.27-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# modernc.org/sqlite is pure Go, so the binary links statically and the final
# image needs nothing but the binary itself.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /shorterbe .

# SQLite writes temporary files into the working directory when it can find no
# temp directory, so the final image gets a real one.
RUN mkdir -p /layout/tmp && chmod 1777 /layout/tmp

FROM scratch

COPY --from=build /layout/tmp /tmp
COPY --from=build /shorterbe /shorterbe

EXPOSE 8080

ENTRYPOINT ["/shorterbe"]
