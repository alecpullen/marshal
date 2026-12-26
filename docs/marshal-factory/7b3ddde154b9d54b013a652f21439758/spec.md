# The Studio downloads less

## The problem

The Studio is often opened from another machine, over a home connection whose upload
is about 5 Mbit/s and is shared with the agents' model requests. Opening it for the
first time downloads about 5.1 MB. After every new build the browser downloads 3.7 MB
again, of which 1.5 MB is the Flutter drawing engine, which has not changed: the
server compares only file dates, and a new build gives every file a new date.

## What changes

**R1. An unchanged file is not downloaded again.** A Studio file whose name has no
content hash carries a tag made from its content. After a new build, a browser that has
the same content is told so and downloads nothing.

**R2. Smaller files where the browser can read them.** The Studio serves Brotli files
to browsers that accept them, and gzip or plain files to the others.

**R3. Fonts are compressed too.** The `.ttf` and `.otf` files get compressed copies, as
the code already does.

**R4. Brotli is optional when building.** A machine without the `brotli` program still
builds a working Studio with gzip copies, and the build says how to get smaller files.
Releases always have them.

## Expected sizes

| | Now | After |
| --- | --- | --- |
| First visit | about 5.1 MB | about 3.5 MB |
| After a new build | 3.7 MB | about 1.7 MB |

Measured on the build of `12a0b3c0f`: app code 2.14 to 1.64 MB, engine 1.55 to 1.22 MB,
fonts and symbols about 1.4 to 0.65 MB.

## What stays the same

- `index.html` is never cached, and files with a hash in their name are kept for good.
- Asking for part of a file, and for headers only, work as they do.
- A compressed copy older than its file is never served.

## Not included

- Fewer or smaller fonts, or splitting the app's code.
- The size of the agents' model requests.
- Compressing the API's answers, which already happens.
