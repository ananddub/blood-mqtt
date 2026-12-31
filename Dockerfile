# syntax=docker/dockerfile:1
# docker build -t dubeyanand/blood-mqtt:latest .
# Builds the broker from src/ and ships it with the libraries it loads, only.

FROM fedora:45@sha256:a7d72ba2745b100a3351087472e5ee7b2450af7cf331e7673007e3817612839c AS build

ARG BLOOD_VERSION=0.0.28
# Terra's signing key for Fedora 45, which everything after terra-release must match.
ARG TERRA_FINGERPRINT=C2AC02124AF114F086592E3C8DDE7D14C1C23D8C

# Blood is packaged by Terra (https://terra.fyralabs.com).
RUN dnf install -y --nogpgcheck --repofrompath 'terra,https://repos.fyralabs.com/terra$releasever' terra-release \
 && gpg --show-keys --with-colons /etc/pki/rpm-gpg/RPM-GPG-KEY-terra45 | grep -q "^fpr:::::::::${TERRA_FINGERPRINT}:" \
 && dnf install -y --setopt=install_weak_deps=False "blood-${BLOOD_VERSION}" clang gcc openssl-devel binutils \
 && dnf clean all

WORKDIR /src
COPY package.blood ./
COPY src ./src

# `generic`: the image must run on any x86-64 CPU, not only the builder's.
RUN BLOOD_CPU=generic blood build --release --lto full -o /out/blood_mqtt \
 && strip --strip-all /out/blood_mqtt

# Gather the binary, its loader and each library it asks for, under their paths.
RUN mkdir -p /rootfs \
 && cp /out/blood_mqtt /rootfs/ \
 && for lib in $(ldd /out/blood_mqtt | grep -o '/[^ ]*' ); do cp --parents -L "$lib" /rootfs/; done \
 && find /rootfs -name '*.so*' -exec strip --strip-unneeded {} + \
 && mkdir /rootfs-data

FROM scratch
COPY --from=build /rootfs/ /
# For --data-dir: a new volume mounted here takes this ownership.
COPY --from=build --chown=65534:65534 /rootfs-data /data
# An unprivileged user: the broker writes only under --data-dir and needs no
# ports below 1024.
USER 65534:65534
EXPOSE 1883 8883 8083 9090
ENTRYPOINT ["/blood_mqtt"]
# Every address, so that `-p` reaches the broker. Arguments given to `docker run`
# replace these: repeat `--bind 0.0.0.0` before adding flags.
CMD ["--bind", "0.0.0.0"]
