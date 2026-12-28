#!/usr/bin/env bash
# The browser, disk and agent tests install only Ubuntu packages. An unrelated
# runner feed has returned HTTP 403 on apt update, including the update that
# Playwright runs internally. Keep the image's own Ubuntu mirrors and signing
# keys, and leave every original sources file intact.
set -euo pipefail
if [[ "${RUNNER_ENVIRONMENT:-}" != github-hosted || "${RUNNER_OS:-}" != Linux ]]; then
  exit 0
fi
sources=/etc/apt/sources.list.d/ubuntu.sources
if [[ ! -s "$sources" ]]; then
  echo "Using the default package sources on this runner."
  exit 0
fi
sudo install -d -m 0755 /etc/apt/simm-ci-sources
sudo install -m 0644 "$sources" /etc/apt/simm-ci-sources/ubuntu.sources
printf '%s\n' 'Dir::Etc::sourceparts "simm-ci-sources";' | sudo tee /etc/apt/apt.conf.d/99simm-ci >/dev/null
echo "Using the Ubuntu package sources for this job."
