# Street map

Without a map file, vitalsink draws routes without streets. With one, **Map** and each workout with a route show them on streets, paths, water and parks. Your server sends the map itself: neither the browser nor the server contacts anybody else while you use it.

## Get a map

You need one file for the region where you move, in the format [PMTiles](https://docs.protomaps.com/pmtiles/) with the [Protomaps basemap](https://docs.protomaps.com/basemaps/downloads), version 4. The data is from [OpenStreetMap](https://www.openstreetmap.org/copyright).

1. Download the [`pmtiles` program](https://github.com/protomaps/go-pmtiles/releases) and compare its SHA-256 with the one on that page.
2. Look up the date of a [current build](https://maps.protomaps.com/builds). Only those of about the last week are kept.
3. Cut out your region: west, south, east, north. This example is Bulgaria.

```sh
mkdir -p map
pmtiles extract https://build.protomaps.com/20261229.pmtiles map/new.pmtiles --bbox=22.3,41.2,28.7,44.3
pmtiles verify map/new.pmtiles
chmod 644 map/new.pmtiles
mv map/new.pmtiles map/streets.pmtiles
```

Reload the page. A restart is not needed, also not for a newer file later.

This download tells Protomaps which region you chose, not where anybody walked. Choose a large one if even that is too much.

| Bulgaria | Size | |
|---|---|---|
| all levels, up to 15 | 498 MB | every path and house |
| `--maxzoom=14` | 276 MB | |
| `--maxzoom=13` | 157 MB | small streets can be missing |

Measured on 29 December 2026. The download took about a minute.

## Without the Compose file

Set `VITALSINK_MAP_FILE` to the path of the file and make it readable for the service. The Compose file sets it to `map/streets.pmtiles` in the folder of vitalsink.

## Good to know

- Only signed-in people get the file. The browser asks for pieces of it by position, so addresses and the log of a proxy do not say which place somebody looked at.
- The browser keeps these pieces for up to a day. Somebody with access to that device could find out which area was shown.
- Routes in an area that the file does not cover are drawn without streets.
- The map needs JavaScript and WebGL 2. Otherwise the drawing without streets stays.
- A file that cannot be used is reported in the log as `the map file cannot be used`.
- The [backup](backup.md) leaves the file out. You can download it again.
