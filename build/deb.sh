#!/bin/sh
# Copyright 2026 defsub
#
# This file is part of TakeoutFM.
#
# TakeoutFM is free software: you can redistribute it and/or modify it under the
# terms of the GNU Affero General Public License as published by the Free
# Software Foundation, either version 3 of the License, or (at your option)
# any later version.
#
# TakeoutFM is distributed in the hope that it will be useful, but WITHOUT ANY
# WARRANTY; without even the implied warranty of MERCHANTABILITY or FITNESS
# FOR A PARTICULAR PURPOSE.  See the GNU Affero General Public License for
# more details.
#
# You should have received a copy of the GNU Affero General Public License
# along with TakeoutFM.  If not, see <https://www.gnu.org/licenses/>.

# Builds takeoutfm-server_<version>_<arch>.deb (make deb): the server, its systemd unit and
# the takeout user. The service is enabled on install but only starts once
# /var/lib/takeout/takeout.yaml or /etc/takeout/takeout.yaml exists (takeout.service).
#
#   build/deb.sh [outdir]     default: dist
set -eu
umask 022

root=$(cd "$(dirname "$0")/.." && pwd)
out=${1:-$root/dist}
version=$(sed -n -e 's/\s*Version = "\(.*\)"\s*/\1/p' "$root/takeout.go" | tr - '~')
arch=$(dpkg --print-architecture)
pkg=takeoutfm-server
# The maintainer from the environment, as Debian's tools take it; not kept in git.
if [ -n "${DEBEMAIL:-}" ]; then
    maintainer="${DEBFULLNAME:-TakeoutFM} <$DEBEMAIL>"
else
    maintainer=TakeoutFM
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
dest=$work/$pkg

mkdir -p "$dest/DEBIAN" "$dest/usr/bin" "$dest/usr/lib/systemd/system" \
    "$dest/usr/lib/sysusers.d" "$dest/usr/share/doc/$pkg"

(cd "$root/cmd/takeout" && CGO_ENABLED=1 go build -trimpath -ldflags '-s -w' -o "$dest/usr/bin/takeout")
install -m 644 "$root/takeout.service" "$dest/usr/lib/systemd/system/takeout.service"
# The unit runs as takeout (User=); its home is the state directory.
echo 'u takeout - "TakeoutFM server" /var/lib/takeout' > "$dest/usr/lib/sysusers.d/takeout.conf"
cat > "$dest/usr/share/doc/$pkg/copyright" <<EOF
Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/
Upstream-Name: TakeoutFM server
Source: https://takeoutfm.com/

Files: *
Copyright: defsub
License: AGPL-3.0-or-later
 See https://www.gnu.org/licenses/agpl-3.0.html
EOF

# Libraries from what the binary links (cgo: SQLite, libc).
mkdir -p "$work/debian"
echo "Source: $pkg" > "$work/debian/control"
depends=$(cd "$work" && dpkg-shlibdeps -O "$dest/usr/bin/takeout" | sed -n 's/^shlibs:Depends=//p')

cat > "$dest/DEBIAN/control" <<EOF
Package: $pkg
Version: $version
Architecture: $arch
Maintainer: $maintainer
Depends: $depends, systemd, init-system-helpers
Section: sound
Priority: optional
Homepage: https://takeoutfm.com/
Description: TakeoutFM server
 Your music, radio, podcasts, movies and TV, served to the TakeoutFM apps and the web.
 Media is read from S3 buckets or local directories. Configure it in
 /var/lib/takeout/takeout.yaml (see https://takeoutfm.com/docs/server/), then
 systemctl start takeout.
EOF

# As dh_installsystemd would: the user, then enable (once) and restart on upgrade.
cat > "$dest/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
if [ "$1" = configure ]; then
    systemd-sysusers /usr/lib/sysusers.d/takeout.conf
    if deb-systemd-helper debian-installed takeout.service; then
        deb-systemd-helper update-state takeout.service >/dev/null || true
    else
        deb-systemd-helper enable takeout.service >/dev/null || true
    fi
    if [ -d /run/systemd/system ]; then
        systemctl --system daemon-reload >/dev/null || true
        [ -z "$2" ] || deb-systemd-invoke try-restart takeout.service >/dev/null || true
    fi
fi
EOF
cat > "$dest/DEBIAN/prerm" <<'EOF'
#!/bin/sh
set -e
if [ "$1" = remove ] && [ -d /run/systemd/system ]; then
    deb-systemd-invoke stop takeout.service >/dev/null || true
fi
EOF
cat > "$dest/DEBIAN/postrm" <<'EOF'
#!/bin/sh
set -e
if [ -d /run/systemd/system ]; then
    systemctl --system daemon-reload >/dev/null || true
fi
if [ "$1" = remove ] && [ -x /usr/bin/deb-systemd-helper ]; then
    deb-systemd-helper mask takeout.service >/dev/null || true
fi
if [ "$1" = purge ] && [ -x /usr/bin/deb-systemd-helper ]; then
    deb-systemd-helper purge takeout.service >/dev/null || true
    deb-systemd-helper unmask takeout.service >/dev/null || true
fi
EOF
chmod 755 "$dest/DEBIAN/postinst" "$dest/DEBIAN/prerm" "$dest/DEBIAN/postrm"

mkdir -p "$out"
dpkg-deb --root-owner-group -Zxz --build "$dest" "$out/${pkg}_${version}_${arch}.deb"
