FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN make build

# A minimal image: certificates and time zones, no shell or package manager.
FROM gcr.io/distroless/static-debian12
COPY --from=build /src/mailroom /usr/local/bin/mailroom
# File types, so imported attachments open with the right program.
COPY --from=build /etc/mime.types /etc/mime.types
# The file picker opens at the home folder, so point it at the mounted PST files.
ENV HOME=/pst
EXPOSE 8420
ENTRYPOINT ["mailroom", "-data", "/data", "-listen", "0.0.0.0:8420", "-tls", "-backup", "/backup"]
