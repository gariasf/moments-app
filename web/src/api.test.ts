import assert from "node:assert/strict";
import { test } from "node:test";
import {
	changeLink,
	deleteMoment,
	deleteSource,
	dismissLink,
	dismissSave,
	fileUrl,
	framesAround,
	getJSON,
	listLinks,
	listMoments,
	listMounts,
	listSaves,
	listSources,
	makeLink,
	makeSave,
	posterUrl,
	renameMoment,
	retrimMoment,
	retrimOpening,
	retryLink,
	retrySave,
	revokeLink,
	send,
	sharingSetUp,
	thumbnailUrl,
	yearStats,
} from "./api.ts";

const failures: [string, () => Promise<Response>, object][] = [
	[
		"the server's text, trimmed, with the status",
		async () =>
			new Response("No Save 3.\n", { status: 404, statusText: "Not Found" }),
		{ name: "Error", message: "No Save 3.", status: 404 },
	],
	[
		"an empty answer's status and status text, with the status",
		async () => new Response("\n", { status: 502, statusText: "Bad Gateway" }),
		{ name: "Error", message: "502 Bad Gateway", status: 502 },
	],
	[
		"an empty answer's status alone when it has no status text",
		async () => new Response(null, { status: 500 }),
		{ name: "Error", message: "500", status: 500 },
	],
	[
		"the page's own sentence when the server can't be reached",
		async () => {
			throw new TypeError("Failed to fetch");
		},
		{
			name: "Error",
			message: "Moments can't be reached. Check the connection and try again.",
		},
	],
];
for (const [name, answer, thrown] of failures)
	test(`a failed request throws ${name}`, async (context) => {
		context.mock.method(globalThis, "fetch", answer);
		await assert.rejects(send("/api/saves/3", { method: "DELETE" }), thrown);
	});

test("an aborted request throws the browser's AbortError as it is", async (context) => {
	const abort = new AbortController();
	abort.abort();
	context.mock.method(
		globalThis,
		"fetch",
		async (_url: string, options?: RequestInit) => {
			throw options?.signal?.reason;
		},
	);
	await assert.rejects(
		send("/api/moments", { signal: abort.signal }),
		(failure: Error) =>
			failure === abort.signal.reason && failure.name === "AbortError",
	);
});

test("an OK answer comes back as it is, after fetch got the options", async (context) => {
	const answer = new Response(null, { status: 204 });
	const fetchStub = context.mock.method(
		globalThis,
		"fetch",
		async () => answer,
	);
	const options = { method: "DELETE" };
	assert.equal(await send("/api/moments/Heat/links/abc", options), answer);
	assert.deepEqual(fetchStub.mock.calls[0].arguments, [
		"/api/moments/Heat/links/abc",
		options,
	]);
});

test("getJSON passes the signal to fetch and returns the parsed body", async (context) => {
	const fetchStub = context.mock.method(globalThis, "fetch", async () =>
		Response.json([{ title: "Heat" }]),
	);
	const { signal } = new AbortController();
	assert.deepEqual(await getJSON("/api/moments", signal), [{ title: "Heat" }]);
	const [url, options] = fetchStub.mock.calls[0].arguments;
	assert.equal(url, "/api/moments");
	assert.equal(options?.signal, signal);
});

test("listMoments asks GET /api/moments with the signal", async (context) => {
	const fetchStub = context.mock.method(globalThis, "fetch", async () =>
		Response.json([{ title: "Heat" }]),
	);
	const { signal } = new AbortController();
	assert.deepEqual(await listMoments(signal), [{ title: "Heat" }]);
	const [url, options] = fetchStub.mock.calls[0].arguments;
	assert.equal(url, "/api/moments");
	assert.equal(options?.signal, signal);
});

const { signal } = new AbortController();
const jsonHeaders = { "Content-Type": "application/json" };
const sent = '{"path":"Films/Heat.mkv","start":1.5,"end":9,"title":"Heat"}';
const linkUrl = "/api/moments/AC%2FDC/links/ab%2Fc%3F";
const requests: [string, () => Promise<unknown>, string, RequestInit][] = [
	[
		"retrimOpening",
		() => retrimOpening("AC/DC", signal),
		"/api/moments/AC%2FDC/retrim",
		{ signal },
	],
	[
		"retrimMoment",
		() => retrimMoment("AC/DC", { path: "Films/Heat.mkv", start: 1.5, end: 9 }),
		"/api/moments/AC%2FDC/retrim",
		{
			method: "POST",
			headers: jsonHeaders,
			body: '{"path":"Films/Heat.mkv","start":1.5,"end":9}',
		},
	],
	[
		"renameMoment",
		() => renameMoment("AC/DC", "Back in Black"),
		"/api/moments/AC%2FDC",
		{
			method: "PATCH",
			headers: jsonHeaders,
			body: '{"title":"Back in Black"}',
		},
	],
	[
		"deleteMoment",
		() => deleteMoment("AC/DC"),
		"/api/moments/AC%2FDC",
		{ method: "DELETE" },
	],
	["listSaves", () => listSaves(signal), "/api/saves", { signal }],
	[
		"makeSave",
		() => makeSave(sent),
		"/api/saves",
		{ method: "POST", headers: jsonHeaders, body: sent },
	],
	["retrySave", () => retrySave(3), "/api/saves/3/retry", { method: "POST" }],
	["dismissSave", () => dismissSave(3), "/api/saves/3", { method: "DELETE" }],
	[
		"listSources at a path",
		() => listSources({ path: "Films/Tom & Jerry" }, signal),
		"/api/sources?path=Films%2FTom+%26+Jerry",
		{ signal },
	],
	[
		"listSources for a search",
		() => listSources({ q: "heat & dust" }, signal),
		"/api/sources?q=heat+%26+dust",
		{ signal },
	],
	[
		"deleteSource",
		() => deleteSource("Uploads/Tom & Jerry.mkv"),
		"/api/sources?path=Uploads%2FTom+%26+Jerry.mkv",
		{ method: "DELETE" },
	],
	[
		"yearStats",
		() => yearStats(2026, signal),
		"/api/stats?year=2026",
		{ signal },
	],
	["sharingSetUp", () => sharingSetUp(), "/api/sharing", {}],
	[
		"makeLink",
		() => makeLink("AC/DC", "Mum", "7d"),
		"/api/moments/AC%2FDC/links",
		{
			method: "POST",
			headers: jsonHeaders,
			body: '{"name":"Mum","expiry":"7d"}',
		},
	],
	[
		"listLinks",
		() => listLinks("AC/DC", signal),
		"/api/moments/AC%2FDC/links",
		{ signal },
	],
	[
		"retryLink",
		() => retryLink("AC/DC", "ab/c?"),
		`${linkUrl}/retry`,
		{ method: "POST" },
	],
	[
		"changeLink",
		() => changeLink("AC/DC", "ab/c?", { expiry: "never" }),
		linkUrl,
		{ method: "PATCH", headers: jsonHeaders, body: '{"expiry":"never"}' },
	],
	[
		"revokeLink",
		() => revokeLink("AC/DC", "ab/c?"),
		`${linkUrl}/revoke`,
		{ method: "POST" },
	],
	[
		"dismissLink",
		() => dismissLink("AC/DC", "ab/c?"),
		linkUrl,
		{ method: "DELETE" },
	],
	["listMounts", () => listMounts(), "/api/mounts", {}],
];
for (const [name, request, url, options] of requests)
	test(`${name} asks ${options.method ?? "GET"} ${url}`, async (context) => {
		const fetchStub = context.mock.method(globalThis, "fetch", async () =>
			Response.json({}),
		);
		await request();
		const [askedUrl, asked] = fetchStub.mock.calls[0].arguments;
		const { signal: askedSignal, ...askedRest } = asked ?? {};
		const { signal: wantedSignal, ...wantedRest } = options;
		assert.equal(askedUrl, url);
		assert.deepEqual(askedRest, wantedRest);
		assert.equal(askedSignal, wantedSignal);
	});

test("framesAround asks once per span and joins what each found, in order", async (context) => {
	const found: Record<string, unknown> = {
		"/api/source/frames?path=Films%2FHeat.mkv&at=1&to=2": {
			keyframes: [1],
			cleanEnds: [1.5],
		},
		"/api/source/frames?path=Films%2FHeat.mkv&at=4&to=5": {
			keyframes: [4],
			cleanEnds: [4.5, 5],
		},
	};
	const fetchStub = context.mock.method(
		globalThis,
		"fetch",
		async (url: string) => Response.json(found[url]),
	);
	const frames = await framesAround(
		"Films/Heat.mkv",
		[
			[1, 2],
			[4, 5],
		],
		signal,
	);
	assert.deepEqual(frames, { keyframes: [1, 4], cleanEnds: [1.5, 4.5, 5] });
	assert.equal(fetchStub.mock.calls.length, 2);
	for (const call of fetchStub.mock.calls)
		assert.equal(call.arguments[1]?.signal, signal);
});

test("a refused Retry carries the server's status", async (context) => {
	context.mock.method(
		globalThis,
		"fetch",
		async () => new Response("the Save hasn't failed\n", { status: 409 }),
	);
	await assert.rejects(retrySave(3), {
		message: "the Save hasn't failed",
		status: 409,
	});
});

test("a Moment's URLs escape its title whole, a thumbnail's its path", () => {
	const title = "AC/DC? #1 at 100%";
	const escaped = "/api/moments/AC%2FDC%3F%20%231%20at%20100%25";
	assert.equal(posterUrl(title), `${escaped}/poster`);
	assert.equal(posterUrl(title, 0), `${escaped}/poster?start=0`);
	assert.equal(fileUrl(title), `${escaped}/file`);
	assert.equal(
		thumbnailUrl("Films/Tom & Jerry.mkv", 61.0004),
		"/api/source/thumbnail?path=Films%2FTom+%26+Jerry.mkv&at=61.000",
	);
});
