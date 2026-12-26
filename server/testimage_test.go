package server

const defaultVerifyImage = `version: v1alpha3
name: verify
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`
