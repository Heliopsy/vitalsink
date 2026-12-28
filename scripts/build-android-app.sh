#!/usr/bin/env bash
# Builds the reviewed commit of HealthLog Sync and signs it with your own key.
# Nothing is installed on this machine: the build runs in containers that are removed.
set -euo pipefail
cd "$(dirname "$0")/.."

# Review docs/android.md again before changing the commit. The number must grow with each update.
commit=ecdf30e161a930741e59baaf53f064c1f0ae024b
version_name=0.6.1
version_code=60199
image=docker.io/library/eclipse-temurin:17-jdk@sha256:ef67070e3ad513fcf1573f5df0ae7c9732cf9f6e75e818f6d2a63a5009ab034d
sdk_tools=commandlinetools-linux-17093898_latest.zip
sdk_sha256=c71a5ad028f8cd0ed744b0876beb0007f93d082a7ba3e215685bb2b6420da9d3

if [ "${1:-}" != --accept-android-licenses ]; then
    echo "The build downloads the Android SDK. Read its licenses at https://developer.android.com/studio/terms" >&2
    echo "If you accept them, run: $0 --accept-android-licenses" >&2
    exit 1
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

echo "fetching the source"
git init -q "$work/app"
# Git checks the content against the commit id.
git -C "$work/app" fetch -q --depth 1 https://github.com/MBombeck/healthlog-android-sync.git "$commit"
git -C "$work/app" checkout -q "$commit"

echo "building, this downloads about 2 GB and takes several minutes"
# This container has network access and runs third-party build tools, so it never sees the key.
podman run --rm --name "vitalsink-android-build-$$" -v "$work:/work:Z" -w /work/app \
    -e ANDROID_HOME=/opt/sdk -e SDK_TOOLS="$sdk_tools" -e SDK_SHA256="$sdk_sha256" \
    "$image" bash -euc '
        mkdir -p "$ANDROID_HOME/cmdline-tools"
        cd "$ANDROID_HOME/cmdline-tools"
        curl -fsSLO "https://dl.google.com/android/repository/$SDK_TOOLS"
        echo "$SDK_SHA256  $SDK_TOOLS" | sha256sum -c --quiet
        jar xf "$SDK_TOOLS"
        mv cmdline-tools latest
        # yes ends with an error when sdkmanager stops reading.
        (yes || true) | sh latest/bin/sdkmanager --licenses >/dev/null
        cd /work/app
        ./gradlew --no-daemon -q assembleGithubRelease "$@"
        cp app/build/outputs/apk/github/release/app-github-release-unsigned.apk /work/unsigned.apk
        cp "$(ls -d "$ANDROID_HOME"/build-tools/* | sort -V | tail -1)/lib/apksigner.jar" /work/
    ' build "-PversionName=$version_name" "-PversionCode=$version_code"

echo "signing"
umask 077
mkdir -p secrets/android bin
if [ ! -s secrets/android/release.jks ]; then
    openssl rand -hex 32 >secrets/android/password
    podman run --rm --network none -v "$PWD/secrets/android:/key:Z" "$image" \
        keytool -genkeypair -keystore /key/release.jks -storepass:file /key/password \
        -alias vitalsink -dname CN=vitalsink -keyalg RSA -keysize 4096 -validity 10000 2>/dev/null
    echo "created secrets/android/release.jks, keep a copy: updates only install with the same key"
fi
podman run --rm --network none -v "$work:/work:Z" -v "$PWD/secrets/android:/key:ro,Z" "$image" bash -euc '
    java -jar /work/apksigner.jar sign --ks /key/release.jks --ks-pass file:/key/password \
        --in /work/unsigned.apk --out /work/healthlog-sync.apk
    java -jar /work/apksigner.jar verify --print-certs /work/healthlog-sync.apk | grep "SHA-256"'
install -m 644 "$work/healthlog-sync.apk" bin/healthlog-sync.apk
echo "bin/healthlog-sync.apk is ready"
