#!/usr/bin/env bash
# Install what the lab of the mover needs from the system. dm-flakey and exfat are
# in the extra modules of the kernel; the lab says so if they cannot be had.
set -euo pipefail

sudo apt-get update -qq
sudo apt-get install -y -qq --no-install-recommends xfsprogs btrfs-progs exfatprogs dmsetup strace >/dev/null
sudo apt-get install -y -qq --no-install-recommends "linux-modules-extra-$(uname -r)" >/dev/null ||
  echo "no extra kernel modules for $(uname -r)"
