---
title: "Run every workflow job in a Paca VM"
state: merged
author: keenan
base: main
head: a952c3aeae74939e824e091f9759911a241573ba
head_ref: feat/paca-only
created: 2026-12-08T02:05:28Z
merged_base: c5ee4f5b7f61befcebdca3166f2f808ec58aaaca
merged_head: a952c3aeae74939e824e091f9759911a241573ba
merged_by: keenan
merged_at: 2026-12-08T02:37:10Z
---
Replace the container executor with Paca for every workflow job.

A Linux job's OCI image is pulled, flattened into a rootfs, imported as a Paca image, and prepared; steps run through paca exec. Image-file recipes build in a disk-backed guest and export their merged rootfs. ci/container is removed, and the container-runtime flags are gone; the old --container-network, --container-memory, and --container-cpus names remain as deprecated aliases.

The runner, cloud-init, systemd unit, and package now install Paca and its Linux guest assets instead of Podman. Linux workflows carry a linux label so a macOS runner does not take them. The Linux verify and docs workflows were run end to end in Paca on a KVM host.
