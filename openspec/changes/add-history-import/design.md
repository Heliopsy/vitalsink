## Context

A file from a maker holds up to millions of values and several gigabytes, and it comes from outside. The rest of the system expects small messages.

## Decisions

### A format is a splitter and a parser

`Read` cuts an archive into bounded messages, and `Parser` turns one message into the common batch. So imports use the same path as every upload: the original is stored first, a replay works without the file, and row-level security applies.

`Read` always cuts the same data the same way. That makes the hash of a message enough to recognise it.

### Same data again

Before a message is stored, its hash is compared with the originals of the same adapter. Known ones are skipped. This also continues an interrupted import. If retention has deleted the originals, or a newer export cuts differently, the record ids still match: they are made of the metric and time, or are the ids of the maker. The version of a record is the time of its last change if the export has one, otherwise a fixed old date, so that a repeated import changes nothing.

### Sources of their own

An import never shares a source with a live connection. For each metric and day the combined values already choose one source and never add. The one known longest wins, unless the person ranks them. Joining imports with live sources by record is not possible, because phones and exports use different ids.

### The upload is a file on disk, the state is a row

The request streams to `VITALSINK_IMPORT_DIR`, because a ZIP needs random access. Only a complete and recognised file gets its final name, `<person>.<import>.zip`, and a row in `import`. The job lists the directory, so it needs no function that sees all people. A row without its file is shown as lost.

With several copies of the service they need to share this directory.

Rejected: storing the upload in PostgreSQL. It would write gigabytes twice and into every backup.

### Limits

4 GB per upload, 150,000 entries, 100 GB unpacked, 100 times the packed size, 32 MB for the list of entries, 1 MB per line or JSON element. The command has no limit on the packed size. Entries are read as streams and never written to disk, so a path cannot reach anything. Suspicious names are refused anyway.

### What is stored of a file

Only parts that a format knows. Personal folders and files of unknown types are not stored, only counted. Heart rate is stored in full as the original and as one average per minute as readings, because five years at one value per second would be a hundred million rows.

### ZIP only

Google also offers TGZ. It has no random access, so it would have to be unpacked to disk. ZIP is the default everywhere.

## Risks

- Google changes names and columns without notice. Everything not recognised is counted and shown.
- The layout was checked against a real but nearly empty export. Types that it did not contain rest on Google's own descriptions and several independent programs, see `docs/backfill.md`.
