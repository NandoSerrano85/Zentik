# The tracker, as a deployment runs it. Built from the repository's root:
#   docker build -f deploy/tracker/Dockerfile -t zentik-tracker .
#
# "-tags deployment" leaves development sign-in out of the program, so no
# setting can turn it on. See tracker/cmd/tracker/dev_off.go.
ARG GO_IMAGE=golang:1.26-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe
ARG RUN_IMAGE=alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f

FROM ${GO_IMAGE} AS build
WORKDIR /src/tracker
COPY tracker/go.mod tracker/go.sum ./
RUN go mod download
COPY tracker/ ./
RUN CGO_ENABLED=0 go build -tags deployment -trimpath -o /out/tracker ./cmd/tracker

# Nothing is installed in the image that runs: the tracker is one program
# with no libraries of its own. The same image runs "tracker prepare", the
# step a deployment runs first as the database's owner.
FROM ${RUN_IMAGE}
RUN adduser -D -H -u 10001 zentik
COPY --from=build /out/tracker /usr/local/bin/tracker
USER 10001
ENV ZENTIK_LISTEN_ADDR=0.0.0.0:8080
EXPOSE 8080
CMD ["tracker", "serve"]
