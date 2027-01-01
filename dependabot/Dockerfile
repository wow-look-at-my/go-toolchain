# syntax=docker/dockerfile:1
FROM ghcr.io/dependabot/dependabot-updater-gomod:v2.0.20261210043050@sha256:8701009e6064328f35433e5dd7120e9d4a5bb887540176dc8ee8f7eb548fcb86

ARG TARGETARCH

USER root

# The base image keeps a stock Go at /opt/go, first on PATH. The fork's tree takes that path, so every go the updater starts is the fork.
RUN rm -rf /opt/go
ADD --unpack=true https://dl.pazer.build/gosmopolitan?branch=master&os=linux&arch=${TARGETARCH} /opt/

USER dependabot

# A tree that does not start on this architecture fails the build here.
RUN /opt/go/bin/go version
