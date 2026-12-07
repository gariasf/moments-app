import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { beginPlay, seek, timeUpdate } from "../web/src/play.ts";
import { MemoryBucket } from "./memory-bucket.js";
import worker, { countedPlay } from "./worker.js";

const exampleRecord = JSON.parse(
	readFileSync(new URL("examples/record.json", import.meta.url), "utf8"),
);
const exampleCounts = JSON.parse(
	readFileSync(new URL("examples/counts.json", import.meta.url), "utf8"),
);

const token = "abcdefghijklmnopqrstuvwxyz";
const origin = "https://share.example.com";
const dayMs = 24 * 60 * 60 * 1000;

function liveBucket(record = {}) {
	const bucket = new MemoryBucket();
	const expires = new Date(Date.now() + dayMs).toISOString();
	bucket.put(
		`links/${token}`,
		JSON.stringify({ ...exampleRecord, expires, ...record }),
	);
	bucket.put(`counts/${token}`, JSON.stringify(exampleCounts));
	return bucket;
}

function fetchFrom(bucket, path, requestInit) {
	return worker.fetch(new Request(`${origin}${path}`, requestInit), {
		BUCKET: bucket,
	});
}

async function snapshot(response) {
	return {
		status: response.status,
		headers: [...response.headers],
		body: await response.text(),
	};
}

test("a live link's page is HTML with its title escaped", async () => {
	const bucket = liveBucket({
		title: `Tom & "Jerry" <script>alert('x')</script>`,
	});
	const response = await fetchFrom(bucket, `/${token}`);
	assert.equal(response.status, 200);
	assert.equal(
		response.headers.get("Content-Type"),
		"text/html; charset=utf-8",
	);
	const page = await response.text();
	assert.match(
		page,
		/<title>Tom &amp; &quot;Jerry&quot; &lt;script&gt;alert\(&#39;x&#39;\)&lt;\/script&gt;<\/title>/,
	);
	assert.doesNotMatch(page, /<script>alert/);
	assert.match(page, new RegExp(`<video[^>]* src="/${token}/video"`));
	assert.match(page, new RegExp(`<video[^>]* poster="/${token}/poster.jpg"`));
	assert.match(page, new RegExp(`<audio[^>]* src="/${token}/video"`));
	assert.match(page, /<audio[^>]* preload="none"/);
});

test("a live link's page carries the tags chat apps preview, and no video for them", async () => {
	const bucket = liveBucket({ title: `Rain & "Tears"` });
	const page = await (await fetchFrom(bucket, `/${token}`)).text();
	const head = /<head>(.*)<\/head>/s.exec(page)[1];
	const tags = Object.fromEntries(
		[
			...head.matchAll(
				/<meta (?:property|name)="((?:og|twitter):[^"]+)" content="([^"]*)">/g,
			),
		].map(([, name, content]) => [name, content]),
	);
	assert.deepEqual(tags, {
		"og:title": "Rain &amp; &quot;Tears&quot;",
		"og:description": "A Moment, on loop",
		"og:site_name": "Moments",
		"og:image": `${origin}/${token}/poster.jpg`,
		"twitter:card": "summary_large_image",
	});
	assert.doesNotMatch(head, /og:video/);
});

test("anything that is not a live link gets the same dead page", async () => {
	const dead = await snapshot(await fetchFrom(new MemoryBucket(), "/"));
	assert.equal(dead.status, 404);
	assert.match(dead.body, /This Moment is no longer shared\./);
	assert.doesNotMatch(dead.body, /<title>|poster/);

	const expired = new Date(Date.now() - 1000).toISOString();
	const cases = {
		"a wrong token": [liveBucket(), `/${"b".repeat(26)}`],
		"an expired link": [liveBucket({ expires: expired }), `/${token}`],
		"a missing record": [new MemoryBucket(), `/${token}`],
		"a token too short": [liveBucket(), `/${token.slice(1)}`],
		"a token in capitals": [liveBucket(), `/${token.toUpperCase()}`],
		"a token with a 1": [liveBucket(), `/${token.slice(1)}1`],
		"a token too long": [liveBucket(), `/${"a".repeat(65)}`],
		"robots.txt": [liveBucket(), "/robots.txt"],
		"favicon.ico": [liveBucket(), "/favicon.ico"],
		"an unknown path under a live token": [liveBucket(), `/${token}/counts`],
		"a trailing slash": [liveBucket(), `/${token}/`],
		"a POST": [liveBucket(), `/${token}`, { method: "POST", body: "{}" }],
		"a PUT to the video": [
			liveBucket(),
			`/${token}/video`,
			{ method: "PUT", body: "x" },
		],
		"a report": [
			liveBucket(),
			`/${token}/report`,
			{ method: "POST", body: "{}" },
		],
		"a record with a malformed share copy name": [
			liveBucket({ copy: "../links/x" }),
			`/${token}`,
		],
		"a record whose expiry is not an instant": [
			liveBucket({ expires: "soon" }),
			`/${token}`,
		],
		"a record whose title is not text": [liveBucket({ title: 7 }), `/${token}`],
		"a record that is not JSON": [
			(() => {
				const bucket = new MemoryBucket();
				bucket.put(`links/${token}`, "not json");
				return bucket;
			})(),
			`/${token}`,
		],
	};
	for (const [name, [bucket, path, requestInit]] of Object.entries(cases)) {
		assert.deepEqual(
			await snapshot(await fetchFrom(bucket, path, requestInit)),
			dead,
			name,
		);
	}
});

function videoBucket() {
	const bucket = liveBucket();
	const video = Uint8Array.from({ length: 1000 }, (_, index) => index % 256);
	bucket.put(`copies/${exampleRecord.copy}.mp4`, video);
	return { bucket, video };
}

test("a live link's video answers Range requests", async () => {
	const { bucket, video } = videoBucket();
	const cases = [
		[undefined, 200, null, [0, 999]],
		["bytes=0-1", 206, "bytes 0-1/1000", [0, 1]],
		["bytes=0-", 206, "bytes 0-999/1000", [0, 999]],
		["bytes=100-199", 206, "bytes 100-199/1000", [100, 199]],
		["bytes=-100", 206, "bytes 900-999/1000", [900, 999]],
		["bytes=900-5000", 206, "bytes 900-999/1000", [900, 999]],
		["bytes=-5000", 206, "bytes 0-999/1000", [0, 999]],
		["bytes=200-100", 200, null, [0, 999]],
		["bytes=0-1,5-6", 200, null, [0, 999]],
		["items=0-1", 200, null, [0, 999]],
	];
	for (const [range, status, contentRange, [first, last]] of cases) {
		const headers = range ? { Range: range } : {};
		const response = await fetchFrom(bucket, `/${token}/video`, { headers });
		assert.equal(response.status, status, range);
		assert.equal(response.headers.get("Content-Type"), "video/mp4", range);
		assert.equal(response.headers.get("Accept-Ranges"), "bytes", range);
		assert.equal(response.headers.get("Content-Range"), contentRange, range);
		assert.equal(
			response.headers.get("Content-Length"),
			String(last - first + 1),
			range,
		);
		assert.deepEqual(
			new Uint8Array(await response.arrayBuffer()),
			video.slice(first, last + 1),
			range,
		);
	}
});

test("a Range starting past the video's end gets 416", async () => {
	const { bucket } = videoBucket();
	for (const range of ["bytes=1000-", "bytes=5000-6000", "bytes=-0"]) {
		const response = await fetchFrom(bucket, `/${token}/video`, {
			headers: { Range: range },
		});
		assert.equal(response.status, 416, range);
		assert.equal(response.headers.get("Content-Range"), "bytes */1000", range);
		assert.equal(response.headers.get("Accept-Ranges"), "bytes", range);
		assert.equal(await response.text(), "", range);
	}
});

test("HEAD on the video sends its headers and no body", async () => {
	const { bucket } = videoBucket();
	const whole = await fetchFrom(bucket, `/${token}/video`, { method: "HEAD" });
	assert.equal(whole.status, 200);
	assert.equal(whole.headers.get("Content-Length"), "1000");
	assert.equal(await whole.text(), "");
	const part = await fetchFrom(bucket, `/${token}/video`, {
		method: "HEAD",
		headers: { Range: "bytes=10-19" },
	});
	assert.equal(part.status, 206);
	assert.equal(part.headers.get("Content-Range"), "bytes 10-19/1000");
	assert.equal(part.headers.get("Content-Length"), "10");
	assert.equal(await part.text(), "");
});

test("a live link's poster is a JPEG", async () => {
	const bucket = liveBucket();
	const poster = Uint8Array.from([0xff, 0xd8, 0xff, 0xe0, 1, 2, 3]);
	bucket.put(`copies/${exampleRecord.copy}.jpg`, poster);
	const response = await fetchFrom(bucket, `/${token}/poster.jpg`);
	assert.equal(response.status, 200);
	assert.equal(response.headers.get("Content-Type"), "image/jpeg");
	assert.deepEqual(new Uint8Array(await response.arrayBuffer()), poster);
	const head = await fetchFrom(bucket, `/${token}/poster.jpg`, {
		method: "HEAD",
	});
	assert.equal(head.status, 200);
	assert.equal(head.headers.get("Content-Type"), "image/jpeg");
	assert.equal(await head.text(), "");
});

test("a live link serves the app's heading face, and a dead one doesn't", async () => {
	const appFace = readFileSync(
		new URL(
			"../web/node_modules/@fontsource/young-serif/files/young-serif-latin-400-normal.woff2",
			import.meta.url,
		),
	);
	const response = await fetchFrom(liveBucket(), `/${token}/heading.woff2`);
	assert.equal(response.status, 200);
	assert.equal(response.headers.get("Content-Type"), "font/woff2");
	assert.deepEqual(
		new Uint8Array(await response.arrayBuffer()),
		new Uint8Array(appFace),
	);
	const dead = await snapshot(await fetchFrom(new MemoryBucket(), "/"));
	assert.deepEqual(
		await snapshot(
			await fetchFrom(new MemoryBucket(), `/${token}/heading.woff2`),
		),
		dead,
	);
});

test("a live link whose share copy is missing gets the dead page", async () => {
	const dead = await snapshot(await fetchFrom(new MemoryBucket(), "/"));
	for (const part of ["video", "poster.jpg"]) {
		assert.deepEqual(
			await snapshot(await fetchFrom(liveBucket(), `/${token}/${part}`)),
			dead,
			part,
		);
	}
});

function inlineHash(page, tag) {
	const inline = new RegExp(`<${tag}>(.*?)</${tag}>`, "s").exec(page)[1];
	return createHash("sha256").update(inline).digest("base64");
}

function expectedPolicy(page) {
	return [
		"default-src 'none'",
		"media-src 'self'",
		"img-src 'self'",
		"font-src 'self'",
		"connect-src 'self'",
		`script-src 'sha256-${inlineHash(page, "script")}'`,
		`style-src 'sha256-${inlineHash(page, "style")}'`,
		"frame-ancestors 'none'",
		"base-uri 'none'",
		"form-action 'none'",
	].join("; ");
}

test("every response carries the headers the spec names", async () => {
	const { bucket } = videoBucket();
	bucket.put(`copies/${exampleRecord.copy}.jpg`, Uint8Array.from([0xff, 0xd8]));
	const responses = {
		page: await fetchFrom(bucket, `/${token}`),
		"dead page": await fetchFrom(bucket, "/"),
		video: await fetchFrom(bucket, `/${token}/video`),
		"video range": await fetchFrom(bucket, `/${token}/video`, {
			headers: { Range: "bytes=0-1" },
		}),
		"video past the end": await fetchFrom(bucket, `/${token}/video`, {
			headers: { Range: "bytes=1000-" },
		}),
		poster: await fetchFrom(bucket, `/${token}/poster.jpg`),
		"plain HTTP": await worker.fetch(
			new Request(`http://share.example.com/${token}`),
			{ BUCKET: bucket },
		),
	};
	for (const [name, response] of Object.entries(responses)) {
		assert.equal(
			response.headers.get("X-Robots-Tag"),
			"noindex, nofollow",
			name,
		);
		assert.equal(
			response.headers.get("X-Content-Type-Options"),
			"nosniff",
			name,
		);
		assert.equal(response.headers.get("Set-Cookie"), null, name);
		for (const [header] of response.headers)
			assert.doesNotMatch(header, /^access-control-/, name);
	}
	const policy = expectedPolicy(await responses.page.clone().text());
	for (const name of ["page", "dead page"]) {
		const response = responses[name];
		assert.equal(response.headers.get("Referrer-Policy"), "no-referrer", name);
		assert.equal(response.headers.get("Content-Security-Policy"), policy, name);
	}
	for (const name of [
		"page",
		"dead page",
		"video",
		"video range",
		"video past the end",
	]) {
		assert.equal(
			responses[name].headers.get("Cache-Control"),
			"no-store",
			name,
		);
	}
});

test("plain HTTP is redirected to HTTPS", async () => {
	const response = await worker.fetch(
		new Request(`http://share.example.com/${token}/video`),
		{ BUCKET: liveBucket() },
	);
	assert.equal(response.status, 301);
	assert.equal(
		response.headers.get("Location"),
		`https://share.example.com/${token}/video`,
	);
});

test("HEAD on the page and the dead page sends their headers and no body", async () => {
	for (const [path, bucket] of [
		[`/${token}`, liveBucket()],
		["/", new MemoryBucket()],
	]) {
		const get = await fetchFrom(bucket, path);
		const head = await fetchFrom(bucket, path, { method: "HEAD" });
		assert.equal(head.status, get.status, path);
		assert.deepEqual([...head.headers], [...get.headers], path);
		assert.equal(await head.text(), "", path);
	}
});

test("a malformed token never reads the bucket, and nothing is written", async () => {
	const bucket = liveBucket();
	const before = new Map(bucket.objects);
	for (const path of [
		"/",
		"/robots.txt",
		`/${token.slice(1)}`,
		`/${token.toUpperCase()}`,
		`/${token}/counts`,
		"/../links",
	]) {
		await fetchFrom(bucket, path);
	}
	assert.deepEqual(bucket.reads, []);
	for (const path of [`/${token}`, `/${token}/video`, `/${token}/poster.jpg`])
		await fetchFrom(bucket, path);
	assert.deepEqual(bucket.objects, before);
});

test("an expiry ahead is live and one behind is dead, the record untouched", async () => {
	const record = (expires) => JSON.stringify({ ...exampleRecord, expires });
	for (const [expires, status] of [
		[new Date(Date.now() + 60_000).toISOString(), 200],
		[null, 200],
		[new Date(Date.now() - 60_000).toISOString(), 404],
	]) {
		const bucket = new MemoryBucket();
		bucket.put(`links/${token}`, record(expires));
		const response = await fetchFrom(bucket, `/${token}`);
		assert.equal(response.status, status, String(expires));
		assert.equal(
			new TextDecoder().decode(bucket.objects.get(`links/${token}`)),
			record(expires),
		);
	}
});

function report(bucket, body, path = `/${token}/report`) {
	return fetchFrom(bucket, path, {
		method: "POST",
		body: typeof body === "string" ? body : JSON.stringify(body),
	});
}

const counts = (bucket) => JSON.parse(bucket.text(`counts/${token}`));

test("a report that goes on a Play adds to the counts and keeps the last Play", async () => {
	const bucket = liveBucket();
	const response = await report(bucket, {
		plays: 0,
		watchedSeconds: 60.25,
		listenedSeconds: 4.5,
		loops: 2,
	});
	assert.equal(response.status, 204);
	assert.equal(await response.text(), "");
	assert.deepEqual(counts(bucket), {
		plays: 3,
		watchedSeconds: 600.25,
		listenedSeconds: 184.5,
		loops: 9,
		lastPlay: "2026-11-24T21:14:03Z",
	});
});

test("a report that begins a Play sets the last Play to the Worker's clock, from no counts yet", async () => {
	const bucket = liveBucket();
	bucket.delete(`counts/${token}`);
	const before = Date.now();
	const response = await report(bucket, {
		plays: 1,
		watchedSeconds: 0,
		listenedSeconds: 0,
		loops: 0,
	});
	assert.equal(response.status, 204);
	const { lastPlay, ...added } = counts(bucket);
	assert.deepEqual(added, {
		plays: 1,
		watchedSeconds: 0,
		listenedSeconds: 0,
		loops: 0,
	});
	assert.match(lastPlay, /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/);
	assert.ok(
		Date.parse(lastPlay) >= before - 1000 && Date.parse(lastPlay) <= Date.now(),
	);
});

test("a report out of bounds, or for a dead link, gets the dead page and writes nothing", async () => {
	const dead = await snapshot(await fetchFrom(new MemoryBucket(), "/"));
	const fine = {
		plays: 1,
		watchedSeconds: 60,
		listenedSeconds: 60,
		loops: 120,
	};
	const expired = new Date(Date.now() - 1000).toISOString();
	const cases = {
		"a body over 1 KB": [liveBucket(), { ...fine, padding: "x".repeat(1024) }],
		"seconds negative": [liveBucket(), { ...fine, watchedSeconds: -1 }],
		"seconds as text": [liveBucket(), { ...fine, listenedSeconds: "5" }],
		"loops missing": [liveBucket(), { ...fine, loops: undefined }],
		"seconds not a number": [liveBucket(), '{"plays":1,"watchedSeconds":NaN}'],
		"more than 120 seconds": [liveBucket(), { ...fine, listenedSeconds: 60.5 }],
		"more than 120 Loops": [liveBucket(), { ...fine, loops: 121 }],
		"two Plays begun": [liveBucket(), { ...fine, plays: 2 }],
		"half a Loop": [liveBucket(), { ...fine, loops: 1.5 }],
		"not JSON": [liveBucket(), "plays=1"],
		null: [liveBucket(), "null"],
		"an expired link": [liveBucket({ expires: expired }), fine],
		"a missing record": [
			(() => {
				const bucket = liveBucket();
				bucket.delete(`links/${token}`);
				return bucket;
			})(),
			fine,
		],
	};
	for (const [name, [bucket, body]] of Object.entries(cases)) {
		const before = new Map(bucket.objects);
		assert.deepEqual(await snapshot(await report(bucket, body)), dead, name);
		assert.deepEqual(bucket.objects, before, name);
	}
	const bucket = liveBucket();
	assert.equal(
		(await report(bucket, fine)).status,
		204,
		"the bounds themselves",
	);
	const wrongToken = liveBucket();
	const before = new Map(wrongToken.objects);
	assert.deepEqual(
		await snapshot(await report(wrongToken, fine, `/${"b".repeat(26)}/report`)),
		dead,
	);
	assert.deepEqual(wrongToken.objects, before);
	assert.deepEqual(
		await snapshot(await fetchFrom(liveBucket(), `/${token}/report`)),
		dead,
		"a GET",
	);
});

test("an endless report gets the dead page once its first KB is read", {
	timeout: 2000,
}, async (context) => {
	const dead = await snapshot(await fetchFrom(new MemoryBucket(), "/"));
	let pulls = 0;
	let cancelled = false;
	const endless = new ReadableStream({
		async pull(controller) {
			pulls++;
			await new Promise((resolve) => setTimeout(resolve));
			if (context.signal.aborted) controller.close();
			else controller.enqueue(new Uint8Array(1024).fill(32));
		},
		cancel() {
			cancelled = true;
		},
	});
	const bucket = liveBucket();
	const before = new Map(bucket.objects);
	const response = await fetchFrom(bucket, `/${token}/report`, {
		method: "POST",
		body: endless,
		duplex: "half",
	});
	assert.deepEqual(await snapshot(response), dead);
	assert.ok(pulls <= 4, `${pulls} pulls`);
	assert.ok(cancelled);
	assert.deepEqual(bucket.objects, before);
});

test("two reports racing for one counts object are both counted", async () => {
	const bucket = liveBucket();
	const responses = await Promise.all([
		report(bucket, {
			plays: 1,
			watchedSeconds: 10,
			listenedSeconds: 0,
			loops: 1,
		}),
		report(bucket, {
			plays: 1,
			watchedSeconds: 0,
			listenedSeconds: 20,
			loops: 2,
		}),
	]);
	assert.deepEqual(
		responses.map((response) => response.status),
		[204, 204],
	);
	assert.ok(bucket.refusedPuts > 0, "the reports raced");
	const { lastPlay, ...added } = counts(bucket);
	assert.deepEqual(added, {
		plays: 5,
		watchedSeconds: 550,
		listenedSeconds: 200,
		loops: 10,
	});
});

test("two reports racing for counts not yet made are both counted", async () => {
	const bucket = liveBucket();
	bucket.delete(`counts/${token}`);
	const begun = { plays: 1, watchedSeconds: 0, listenedSeconds: 0, loops: 0 };
	await Promise.all([report(bucket, begun), report(bucket, begun)]);
	assert.ok(bucket.refusedPuts > 0, "the reports raced");
	assert.equal(counts(bucket).plays, 2);
});

test("the page counts a Play as the app does", () => {
	const watching = {
		durationSeconds: 10,
		visible: true,
		muted: false,
		pictureInPicture: false,
		airPlay: false,
	};
	const hidden = { visible: false };
	const sequences = {
		watched: [[0], [0.25], [0.5], [3], [7.75]],
		paused: [[2], [2], [2]],
		"seek back": [[1], [6], "seek", [2], [2.25], [1.5]],
		wrap: [[8], [9.5], [9.9], [0.2], [1], [9.75], [0.5]],
		"hidden with sound": [
			[0],
			[1, hidden],
			[4, hidden],
			[9.8, hidden],
			[0.1],
			[2],
		],
		"hidden muted": [
			[0, { muted: true }],
			[3, { ...hidden, muted: true }],
			[5],
		],
		"Picture in Picture": [
			[0],
			[2, { ...hidden, pictureInPicture: true }],
			[9.9, { ...hidden, pictureInPicture: true }],
			[0.3, hidden],
			[1],
		],
	};
	const compared = [
		"watchedSeconds",
		"listenedSeconds",
		"loops",
		"positionSeconds",
		"audience",
	];
	const fields = (play) =>
		Object.fromEntries(compared.map((field) => [field, play[field]]));
	for (const [name, [[firstSeconds, firstFields], ...steps]] of Object.entries(
		sequences,
	)) {
		const first = { ...watching, ...firstFields, timeSeconds: firstSeconds };
		let app = beginPlay(first, "2026-12-07T10:00:00+01:00", false);
		let page = countedPlay(undefined, first);
		assert.deepEqual(fields(page), fields(app), name);
		for (const step of steps) {
			if (step === "seek") {
				app = seek(app);
				page = { ...page, sought: true };
				continue;
			}
			const [timeSeconds, stepFields] = step;
			const clock = { ...watching, ...stepFields, timeSeconds };
			app = timeUpdate(app, clock);
			page = countedPlay(page, clock);
			assert.deepEqual(fields(page), fields(app), `${name} at ${timeSeconds}`);
		}
	}
});

test("a report that loses the race four times is dropped", async () => {
	const bucket = liveBucket();
	const before = new Map(bucket.objects);
	bucket.put = async () => {
		bucket.refusedPuts++;
		return null;
	};
	const response = await report(bucket, {
		plays: 1,
		watchedSeconds: 1,
		listenedSeconds: 0,
		loops: 0,
	});
	assert.equal(response.status, 204);
	assert.equal(bucket.refusedPuts, 4);
	assert.deepEqual(bucket.objects, before);
});
