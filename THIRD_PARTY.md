# Third-party software

This file lists software shipped with or vendored into the HomeSphere image
that is not covered by the project's own license. The image carries this
file and the license texts under `/usr/share/doc/smarthome/`. Go and npm dependencies of
the core and the web UI are listed in `go.mod` and `web/package-lock.json`.

## Zigbee2MQTT

- Version: 2.14.3 (pinned in `deploy/Dockerfile`; the source archive is
  verified by SHA-256)
- License: GPL-3.0
- Source: https://github.com/Koenkk/zigbee2mqtt (tag `2.14.3`). The
  corresponding source of the program in the image is exactly that tag's
  archive, https://github.com/Koenkk/zigbee2mqtt/archive/refs/tags/2.14.3.tar.gz
  (SHA-256 `98eca6524601e67b568d6d14650e87eae71ced8a46ae1bfb7f4c42cf2c953dfc`),
  with the dependencies fixed by its `pnpm-lock.yaml`; the build steps are in
  `deploy/Dockerfile` (stage `zigbee2mqtt`). Its license text is in the image
  at `/opt/zigbee2mqtt/LICENSE` (also `/usr/share/doc/smarthome/LICENSE.zigbee2mqtt`).
- Use: the Zigbee plugin starts it as a separate program (child process,
  `node /opt/zigbee2mqtt/index.js`) and talks to it only over MQTT. It is
  built unmodified from the tagged source with its own lockfile
  (`pnpm-lock.yaml`) and installed in the image under `/opt/zigbee2mqtt`.
  Its license applies to Zigbee2MQTT and its dependencies, not to the
  HomeSphere code, which does not link against it.

## Node.js

- Version: 22.24.0, taken from the digest-pinned `node:22-bookworm-slim` image
  (`deploy/Dockerfile`); the `node` binary is copied to `/usr/local/bin/node`.
- License: MIT (with the licenses of its bundled components); the full text
  of that version is in the image at `/usr/share/doc/smarthome/LICENSE.nodejs`.
- Source: https://github.com/nodejs/node
- Use: runtime for Zigbee2MQTT and the Matter plugin.

## go2rtc

- Version: 1.9.15 (pinned in `deploy/Dockerfile`; the release binaries
  `go2rtc_linux_amd64` and `go2rtc_linux_arm64` are verified by SHA-256:
  amd64 `20b46c6910734cb05ecefb234066f36868ff19b42ba1418a7a32e13a3e035712`,
  arm64 `af416f22b21a24ab83b8d78642190b4932ae695b4e386853f11d1b0319781763`)
- License: MIT; the text of that version is in the image at
  `/usr/share/doc/smarthome/LICENSE.go2rtc`.
- Source: https://github.com/AlexxIT/go2rtc (tag `v1.9.15`)
- Use: camera live video. The core starts the unmodified binary
  (`/usr/local/bin/go2rtc`) as a separate program on demand, bound to
  127.0.0.1, and talks to it over its local HTTP API and WebSocket.

## mochi-mqtt (embedded MQTT broker)

- Version: v2.7.9, vendored and patched in `third_party/mochi-mqtt`
- License: MIT (`third_party/mochi-mqtt/LICENSE.md`)
- Source: https://github.com/mochi-mqtt/server
- Changes: see `third_party/mochi-mqtt/PATCHES.md`.

## matter.js

- Version: 0.18.0 (`@matter/main`, `@matter/nodejs` and their `@matter/*`
  packages, pinned exactly in `plugins-src/matter/package.json` and
  `package-lock.json`)
- License: Apache-2.0 (https://www.apache.org/licenses/LICENSE-2.0)
- Source: https://github.com/matter-js/matter.js (tag `v0.18.0`)
- Use: the Matter plugin's controller. It is bundled unmodified, together
  with the plugin SDK, into `plugins/matter/dist/main.js` (esbuild); the
  bundle keeps the packages' license comments at its end. Bundled with it
  (see `plugins-src/matter/package-lock.json` for exact versions):
  `@noble/hashes`, `@noble/curves`, `@noble/post-quantum` (MIT, dependencies
  of matter.js), and from the plugin SDK `@grpc/grpc-js` and
  `@grpc/proto-loader` (Apache-2.0), `@bufbuild/protobuf` (Apache-2.0 AND
  BSD-3-Clause) and their dependencies (`@js-sdsl/ordered-map` MIT,
  `protobufjs` and `@protobufjs/*` BSD-3-Clause, `long` Apache-2.0,
  `lodash.camelcase` MIT). matter.js's SQLite storage drivers are replaced by
  stubs in the bundle (the plugin uses its file storage).

## Leaflet (Karte)

- Version: 1.9.4 (`leaflet`, pinned exactly in `web/package.json` and
  `web/package-lock.json`; types from `@types/leaflet`, MIT, development only)
- License: BSD-2-Clause (text below)
- Source: https://github.com/Leaflet/Leaflet (tag `v1.9.4`)
- Use: the map of the Karte dashboard and widget. Bundled unmodified into the
  web interface as a chunk of its own, together with its style sheet; loaded
  only when a map is on screen. No marker images or other files are fetched
  from outside: the map tiles come through the core's own tile proxy
  (`internal/maptiles`). By default the map is the vector map below (MapLibre
  inside a Leaflet layer); Leaflet draws the image tiles of the fallback, or
  of the tile server the administrator chose (default address:
  https://tile.openstreetmap.org, map data (c) OpenStreetMap contributors,
  ODbL, https://www.openstreetmap.org/copyright; the credit is shown on the
  map).

```
BSD 2-Clause License

Copyright (c) 2010-2023, Volodymyr Agafonkin
Copyright (c) 2010-2011, CloudMade
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.

2. Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

## MapLibre GL JS (Karte, Vektorkarte)

- Version: 6.22.0 (`maplibre-gl`, pinned exactly in `web/package.json` and
  `web/package-lock.json`)
- License: BSD-3-Clause (text below); the package's `LICENSE.txt` adds the
  notices of code taken from mapbox-gl-js up to v1.13 (BSD-3-Clause, (c) 2020
  Mapbox), glfx.js (MIT, (c) 2011 Evan Wallace) and d3-color (BSD-3-Clause,
  (c) 2010-2016 Mike Bostock)
- Source: https://github.com/maplibre/maplibre-gl-js (tag `v6.22.0`)
- Use: draws the vector map of the Karte dashboard and widget in the browser
  (WebGL 2). Bundled unmodified, with its style sheet and its worker file
  (`maplibre-gl-worker.mjs`, served from the app's own origin), as chunks of
  their own that are loaded only when a map is on screen.

```
Copyright (c) 2023, MapLibre contributors

All rights reserved.

Redistribution and use in source and binary forms, with or without modification,
are permitted provided that the following conditions are met:

    * Redistributions of source code must retain the above copyright notice,
      this list of conditions and the following disclaimer.
    * Redistributions in binary form must reproduce the above copyright notice,
      this list of conditions and the following disclaimer in the documentation
      and/or other materials provided with the distribution.
    * Neither the name of MapLibre GL JS nor the names of its contributors
      may be used to endorse or promote products derived from this software
      without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR
CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL,
EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO,
PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR
PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF
LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING
NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

## MapLibre GL Leaflet (Karte, Vektorkarte)

- Version: 0.1.4 (`@maplibre/maplibre-gl-leaflet`, pinned exactly in
  `web/package.json` and `web/package-lock.json`)
- License: ISC (text below)
- Source: https://github.com/maplibre/maplibre-gl-leaflet (tag `v0.1.4`)
- Use: puts a MapLibre map into a Leaflet layer, so that markers, zones and
  the keyboard control of the Leaflet map stay as they are. Bundled
  unmodified into the same lazily loaded chunk group as MapLibre.

```
Copyright (c) 2021 MapLibre contributors

Copyright (c) 2014, Mapbox

Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF
OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
```

## VersaTiles Style (Karte, Vektorkarte)

- Version: 9.1.3 (`@versatiles/style`, pinned exactly in `web/package.json`
  and `web/package-lock.json`; a development dependency: it runs at build
  time only and is not part of the web interface)
- License: MIT, (c) 2023-2026 yetzt, Michael Kreil
- Source: https://github.com/versatiles-org/versatiles-style (tag `v9.1.3`)
- Use: `web/scripts/map-style.mjs` builds the MapLibre styles (light and dark,
  labels in German and English) of the map from its "colorful" cartography
  and writes them as static files (`map/style-*.json`) into the build. The
  styles name the core's own addresses only. The symbol sprite sheets and the
  glyphs they refer to are served by OpenStreetMap's vector tile service
  (https://vector.openstreetmap.org) through the core's proxy; the icons of
  the sheets are Maki and Temaki (CC0) and drawings of the VersaTiles
  project (CC0).

## Colours of Home Assistant's map (Karte, Vektorkarte)

- File: `web/src/lib/map/ha-palette.json` (light and dark palette)
- License: Apache-2.0 (https://www.apache.org/licenses/LICENSE-2.0),
  (c) Home Assistant / Open Home Foundation
- Source: `src/common/map/ha-map-palette.ts` of
  https://github.com/home-assistant/frontend (the colours of the default
  map style, "VersaTiles colorful repainted to the Open Home Foundation
  vector map concept"). Only the colour values are taken (as JSON, in the
  names of the VersaTiles colour keys); the technique (vector tiles through a
  core proxy, MapLibre in a Leaflet layer, raster fallback) is re-implemented.

## OpenStreetMap vector tiles (Karte, Vektorkarte)

- Data: (c) OpenStreetMap contributors, ODbL,
  https://www.openstreetmap.org/copyright; the credit is shown on the map.
- Service: https://vector.openstreetmap.org (Shortbread schema, tiles, glyphs
  and sprites). The core fetches them with an identifying User-Agent, caches
  them (tiles 7 days) and hands them to signed-in users; the browser never
  loads from that server. Usage policy of the service applies; no bulk
  downloads.

## Marken-Logos (Simple Icons)

- `plugins/zigbee/ui/logo.svg`: das Zigbee-Logo aus dem Paket `simple-icons` 16.39.0
  (https://simpleicons.org, Lizenz CC0-1.0), nur um die Markenfarbe `#EB0443` als `fill` ergaenzt.
- Die Marke "Zigbee" gehoert der Connectivity Standards Alliance; das Logo steht nur zur Kennzeichnung der
  Integration und bedeutet keine Billigung oder Partnerschaft. Marken und Logos gehoeren ihren jeweiligen Inhabern.
