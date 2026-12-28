## Context

A file from a maker holds up to millions of values and several gigabytes, and it comes from outside. The rest of the system expects small messages.

## Decisions

### A format is a splitter and a parser

`Read` cuts an archive into bounded messages, and `Parser` turns one message into the common batch. So imports use the same path as every upload: the original is stored first, a replay works without the file, and row-level security applies.

`Read` always cuts the same data the same way. That makes the hash of a message enough to recognise it.

### Same data again

Before a message is stored, its hash is compared with the originals of the same adapter. Known ones are skipped. This also continues an interrupted import. If retention has deleted the originals, or a newer export cuts differently, the record ids still match: they are made of the metric and time, or are the ids of the maker. The version of a record is the time of its last change if the export has one, otherwise a fixed old date, so that a repeated import changes nothing.

### Sources of their own

An import never shares a source with a live connection. For each metric and day the combined values already choose one source and never add. Live sources come before files, because the last day of a file is not complete and an old file must not change what a day showed. Among files, the totals that a maker formed over all devices come first, then the source known longest. The person can rank them otherwise. The order is one SQL function, used by the views and the settings. Joining imports with live sources by record is not possible, because phones and exports use different ids.

### The upload is a file on disk, the state is a row

The request streams to `VITALSINK_IMPORT_DIR`, because a ZIP needs random access. Only a complete and recognised file gets its final name, `<person>.<import>.zip`, and a row in `import`. The job lists the directory, so it needs no function that sees all people. A row without its file is shown as lost.

With several copies of the service they need to share this directory.

Rejected: storing the upload in PostgreSQL. It would write gigabytes twice and into every backup.

### Limits

4 GB per upload, 150,000 entries, 100 GB unpacked, 100 times the packed size, 32 MB for the list of entries, 1 MB per line or JSON element. The command has no limit on the packed size. Entries are read as streams and never written to disk, so a path cannot reach anything. Suspicious names are refused anyway.

### What is stored of a file

Everything about health, because people must be able to move all of it away again. What a format knows becomes readings and sessions. The rest is stored too: rows and elements next to the known ones, and whole files through the package `keep`, which cuts large files and joins small ones. The parsers count them by type. When a later version learns a type, a replay finds it. Where a message ends in `keep` depends on the names in it, so that one more file in a later export does not store all others again.

Folders and tables about other people, the app or purchases are not stored, only counted. A profile is reduced to the columns about the body.

Rejected: storing the whole file as one original. It could not be read in pieces, would be stored completely again with each newer export, and would hold what is not about health.

Heart rate is stored in full as the original and as one average per minute as readings, because five years at one value per second would be a hundred million rows.

### ZIP only

Google also offers TGZ. It has no random access, so it would have to be unpacked to disk. ZIP is the default everywhere.

### Names that are not UTF-8

Go cannot open them, and guessing the encoding could mix up files. The archive is refused with a hint to make it again.

## Risks

- What is kept but not shown makes the database larger.
- Google changes names and columns without notice. Everything not recognised is counted and shown.
- The layout of Google was checked against a real but nearly empty export. Types that it did not contain rest on Google's own descriptions and several independent programs, see `docs/backfill.md`.
