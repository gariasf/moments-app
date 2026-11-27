# The share Worker

`worker.js` is everything a Viewer's browser reaches for a share link (ADR-0006): it answers a live link's page, video and poster from the bucket, the app's heading face (Young Serif's latin file from `@fontsource/young-serif`, held in `worker.js` as base64), a Viewer's reports added to the link's counts, and one identical dead page for everything else. It is plain JavaScript with no dependencies and no build, and it is deployed by hand whenever it changes; the app never deploys it.

## The bucket's layout

The Umbrel writes the first three; the Worker reads them by exact key and never lists the bucket.

| Key | Holds |
|---|---|
| `links/<token>` | a link's record, as in [`examples/record.json`](examples/record.json): the title, `expires` as an RFC 3339 instant or `null` for never, and `copy`, the share copy's name |
| `copies/<copy>.mp4` | the share copy's video |
| `copies/<copy>.jpg` | its poster |
| `counts/<token>` | a link's counts, as in [`examples/counts.json`](examples/counts.json), written by the Worker |

A token and a share copy's name are 26 to 64 characters of `a` to `z` and `2` to `7`. The Worker's tests read the two examples, and the server's tests are to read them too once it writes the bucket, so a field renamed on one side fails the other.

## Tests

```sh
node --test worker/worker.test.js
```

They call the fetch handler with a bucket held in memory, and compare the heading face with `web/`'s copy, so `npm ci` in `web/` comes first. CI runs them.

## Deploying by hand

In the Cloudflare dashboard, on the account that holds the `moments-share` bucket:

1. **Workers & Pages → `moments-share` → Edit code**: replace the code with `worker.js` from this folder, and deploy.
2. **Settings → Bindings**: an R2 bucket binding named `BUCKET`, to `moments-share`.
3. **Settings → Domains & Routes**: the share hostname as a custom domain; `workers.dev` and preview URLs disabled.
4. **Settings → Observability**: Workers Logs and traces disabled, since they would record tokens.
5. Check from a terminal, with the share hostname in place of `share.example.com`:

   ```sh
   curl -sI https://share.example.com/ | head -1      # HTTP/2 404
   curl -sI http://share.example.com/ | grep -i ^location  # https://share.example.com/
   ```
