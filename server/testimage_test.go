package server

const defaultVerifyImage = `version: v1alpha2
name: verify
platform:
  os: linux
  arch: amd64
from: scratch
bootstrap:
  linux:
    rootfs: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`
