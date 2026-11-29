#!/bin/bash

set -euo pipefail

# ensure git is in the correct branch and has latest from remote, including tags.
git checkout master
git pull origin master
git fetch --tags origin

# the image must be built from exactly the tagged commit.
if ! git diff --quiet HEAD; then
  echo "Working tree has uncommitted changes. Commit or stash them before releasing."
  exit 1
fi

# the version is the v* tag on the current master commit.
tags=$(git tag --points-at HEAD --list 'v*')
if [[ -z "$tags" ]]; then
  echo "No v* tag points at the latest master commit ($(git rev-parse --short HEAD)). Tag it first, e.g. by publishing a GitHub release."
  exit 1
fi
if [[ $(wc -l <<< "$tags") -ne 1 ]]; then
  echo "More than one v* tag points at the latest master commit:"
  echo "$tags"
  exit 1
fi
version=$tags
echo "Version: $version"

# check version is in the correct format.
if ! [[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "Version ($version) is in the wrong format. Expected vMAJOR.MINOR.PATCH."
  exit 1
fi

# use the toolchain version, falling back to the go version if toolchain is omitted.
go_version=$(go mod edit -json | jq -r '.Toolchain // .Go' | sed 's/go//')
echo "Go Version: $go_version"
if ! [[ "$go_version" =~ ^[0-9]+\.[0-9]+(\.[0-9]+)?$ ]]; then
  echo "Go Version ($go_version) is in the wrong format."
  exit 1
fi

if docker manifest inspect "githubexporter/github-exporter:$version" > /dev/null 2>&1; then
    echo "Image for version ($version) already exists on the registry. Skipping build."
    exit 1
fi

docker buildx build --platform linux/amd64,linux/arm64 \
  --build-arg "GOLANG_VERSION=$go_version" \
  --label "org.opencontainers.image.version=$version" \
  --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" \
  -t githubexporter/github-exporter:latest \
  -t "githubexporter/github-exporter:$version" \
  --push .
