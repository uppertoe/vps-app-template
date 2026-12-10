perl -0pi -e 's{^(FROM golang:[^@\s]+)\@sha256:[0-9a-f]{64}(?=\s|$)}{$1}m' Dockerfile
