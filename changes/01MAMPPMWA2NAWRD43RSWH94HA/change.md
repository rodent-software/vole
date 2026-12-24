---
title: "Install makepkg utilities for repo-add in the Vole release image"
state: open
author: keenan
base: main
head: 9387fd8c50f61d80ab29a39291d59a2c022657b9
head_ref: fix/release-makepkg
created: 2026-12-24T18:58:32Z
---
The release image's repo-add needs /usr/share/makepkg/util/compress.sh from the makepkg package, which the old prebuilt image supplied and the new scratch release image lacked. Add makepkg beside pacman-package-manager so the pacman repository step succeeds.
