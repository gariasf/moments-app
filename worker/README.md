# The share Worker

`worker.js` is everything a Viewer's browser reaches for a share link (ADR-0006): it answers a live link's page, video and poster from the bucket, the app's heading face (Young Serif's latin file from `@fontsource/young-serif`, held in `worker.js` as base64), a Viewer's reports added to the link's counts, and one identical dead page for everything else. It is plain JavaScript with no dependencies and no build, and it is deployed by hand whenever it changes; the app never deploys it.

## The bucket's layout

The Umbrel writes and removes all four. The Worker reads them by exact key and never lists the bucket, and the only one it writes is `counts/<token>`.

| Key | Holds |
|---|---|
| `links/<token>` | a link's record, as in [`examples/record.json`](examples/record.json): the title, `expires` as an RFC 3339 instant or `null` for never, and `copy`, the share copy's name |
| `copies/<copy>.mp4` | the share copy's video |
| `copies/<copy>.jpg` | its poster |
| `counts/<token>` | a link's counts, as in [`examples/counts.json`](examples/counts.json). The Worker adds each Viewer's report to them; the Umbrel reads them, puts back the counts it holds when it publishes a missing record again, and removes them once the link ends |

A token and a share copy's name are 26 to 64 characters of `a` to `z` and `2` to `7`. The Worker's tests and the server's both read the two examples, so a field renamed on one side fails the other.

## The server's credential: `share.env`

The server reads the bucket's credential from the file `share.env` in its app data folder, the one `MOMENTS_DATA` names, once as it starts. With no such file, sharing isn't set up and the server runs without it. The file holds one `NAME=value` a line, the value bare or in single or double quotes. It needs all five of these names, and ignores any other:

| Name | Holds |
|---|---|
| `SHARE_R2_ENDPOINT` | the bucket's S3 endpoint at Cloudflare, `https://<account id>.r2.cloudflarestorage.com` |
| `SHARE_BUCKET` | the bucket's name |
| `SHARE_R2_ACCESS_KEY_ID` | the credential's key |
| `SHARE_R2_SECRET_ACCESS_KEY` | the credential's secret |
| `SHARE_HOSTNAME` | the hostname Share links are under |

When a name is missing or empty, the server logs which, and sharing stays off. Neither the key nor the secret goes into a log, an error or a response.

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
