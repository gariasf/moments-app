// The browser-check harness (#16): opens a check page from this folder in the system WebKit and in
// headless Chrome on the Mac, both muted, and returns what the page posts back to /results. It needs
// no packages: a short Swift program drives WebKit, and Node's own WebSocket drives Chrome.
import { execFile, execFileSync, spawn, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import {
	createReadStream,
	existsSync,
	mkdtempSync,
	readFileSync,
	renameSync,
	rmSync,
	statSync,
	writeFileSync,
} from "node:fs";
import { createServer } from "node:http";
import { stripTypeScriptTypes } from "node:module";
import { homedir, tmpdir } from "node:os";
import { extname, join } from "node:path";
import { Readable } from "node:stream";
import { pipeline } from "node:stream/promises";
import { setTimeout as sleep } from "node:timers/promises";
import { promisify } from "node:util";

const CHROME = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
// CI's image and FFmpeg (.github/workflows/ci.yml), on amd64 like CI and the Umbrel.
const IMAGE =
	"debian:trixie-slim@sha256:62bd423aeee912639ca8ee681c2b762cb3e25137e0a92b20be455898a9f034ad";
const FFMPEG_VERSION = "7:7.1.5-0+deb13u1";
const LIMIT_S = 60; // for a page to post its results, unless runPage is given another
const TYPES = {
	".html": "text/html; charset=utf-8",
	".mp4": "video/mp4",
	".m4a": "audio/mp4",
};

// Engines still open when this process exits, however it exits, are killed with it.
const running = new Set();
process.on("exit", () => {
	for (const engine of running) engine.kill();
});

// Runs command on the Umbrel with input on its stdin. Agents only read there, outside
// /home/umbrel/moments-check and /tmp (docs/agents/workflow.md, The Umbrel).
export function onUmbrel(command, input = "") {
	return execFileSync(
		"ssh",
		[
			"-o",
			"BatchMode=yes",
			"-i",
			join(homedir(), ".ssh/umbrel_moments"),
			"umbrel@umbrel.local",
			command,
		],
		{ input, encoding: "utf8" },
	);
}

// Gives the folder the shell `lines` ran in, under CI's FFmpeg in Docker, and what they printed.
export function makeMedia(lines) {
	const script = [
		`apt-get update -qq && apt-get install -qq -y --no-install-recommends ffmpeg=${FFMPEG_VERSION} >/dev/null`,
		...lines,
	].join("\n");
	const folder = join(
		tmpdir(),
		`moments-media-${createHash("sha256")
			.update(IMAGE + script)
			.digest("hex")
			.slice(0, 12)}`,
	);
	if (!existsSync(folder)) {
		console.log("Making the media with FFmpeg 7.1.5 in Docker");
		const work = mkdtempSync(`${folder}-`);
		const made = spawnSync(
			"docker",
			[
				"run",
				"--rm",
				"--platform",
				"linux/amd64",
				"-e",
				"DEBIAN_FRONTEND=noninteractive",
				"-v",
				`${work}:/out`,
				"-w",
				"/out",
				IMAGE,
				"sh",
				"-ec",
				script,
			],
			{ encoding: "utf8" },
		);
		if (made.status !== 0) {
			rmSync(work, { recursive: true, force: true });
			console.log(`FFmpeg in Docker exited with ${made.status ?? made.error}`);
			console.log(made.stderr?.trimEnd().split("\n").slice(-15).join("\n"));
			process.exit(1);
		}
		writeFileSync(join(work, "output.txt"), made.stdout);
		renameSync(work, folder);
	}
	return { folder, output: readFileSync(join(folder, "output.txt"), "utf8") };
}

/**
 * Opens `page`, a file in this folder with any query, in both engines at once. The files in
 * `media` are served under /media/, the UI's modules in web/src under /src/ as JavaScript, and
 * any other path that isn't a file here goes on to `api`: the URL of the Moments server, the app
 * and its /api/ alike, or a function taking a Request and giving a Response, a Worker's fetch
 * handler say, whose headers all reach the engine. The page hides and shows itself with
 * `setHidden`: in WebKit `window.webkit.messageHandlers.setHidden.postMessage(true)`, in Chrome
 * `window.setHidden("true")`. It taps an element, with the gesture sound needs, with `tap` and
 * the element's selector, the same way; with `tap` in the page's query, sound needs a gesture
 * in both engines and WebKit's view stays muted. `script`, when given, runs at the start of
 * every document the engines load, unbound by
 * the page's Content Security Policy.
 * Each engine gives what its page posted (`{ results }` or `{ error }`) within `limitS` seconds,
 * or an `error` saying why nothing came, and a `log` of what the engine said.
 */
export async function runPage(page, media, api, limitS = LIMIT_S, script) {
	const posts = {
		webkit: Promise.withResolvers(),
		chrome: Promise.withResolvers(),
	};
	const server = createServer(async (request, response) => {
		const { pathname, searchParams } = new URL(request.url, "http://localhost");
		if (request.method === "POST" && pathname === "/results") {
			const body = [];
			for await (const chunk of request) body.push(chunk);
			posts[searchParams.get("engine")]?.resolve(
				JSON.parse(Buffer.concat(body)),
			);
			return response.writeHead(204).end();
		}
		if (pathname.startsWith("/src/") && pathname.endsWith(".ts"))
			return serveModule(response, join(import.meta.dirname, "..", pathname));
		const inMedia = pathname.startsWith("/media/");
		const path = inMedia
			? join(media, pathname.slice(7))
			: join(import.meta.dirname, pathname);
		if (api && !inMedia && !isFile(path)) return proxy(request, response, api);
		serve(request, response, path);
	});
	server.listen(0, "127.0.0.1");
	await once(server, "listening");
	const url = `http://127.0.0.1:${server.address().port}/${page}${page.includes("?") ? "&" : "?"}engine=`;
	const temporaryFolder = mkdtempSync(join(tmpdir(), "moments-check-"));
	try {
		const [webkit, chrome] = await Promise.all([
			inWebKit(
				`${url}webkit`,
				posts.webkit.promise,
				temporaryFolder,
				limitS,
				script,
			),
			inChrome(
				`${url}chrome`,
				posts.chrome.promise,
				temporaryFolder,
				limitS,
				script,
			),
		]);
		return { webkit, chrome };
	} finally {
		server.close();
		server.closeAllConnections();
		rmSync(temporaryFolder, { recursive: true, force: true });
	}
}

function isFile(path) {
	try {
		return statSync(path).isFile();
	} catch {
		return false;
	}
}

// A file with single-range requests, which WebKit needs to play media.
function serve(req, res, path) {
	let size;
	try {
		const stat = statSync(path);
		if (!stat.isFile()) throw new Error("not a file");
		size = stat.size;
	} catch {
		return res.writeHead(404).end();
	}
	const headers = {
		"Content-Type": TYPES[extname(path)] ?? "application/octet-stream",
		"Cache-Control": "no-store",
	};
	const range = /^bytes=(\d*)-(\d*)$/.exec(req.headers.range ?? "");
	let [start, end] = [0, size - 1];
	if (range && (range[1] || range[2])) {
		start = range[1] ? Number(range[1]) : Math.max(size - Number(range[2]), 0);
		end =
			range[1] && range[2] ? Math.min(Number(range[2]), size - 1) : size - 1;
		if (start > end)
			return res.writeHead(416, { "Content-Range": `bytes */${size}` }).end();
		headers["Content-Range"] = `bytes ${start}-${end}/${size}`;
	}
	res.writeHead(headers["Content-Range"] ? 206 : 200, {
		...headers,
		"Content-Length": end - start + 1,
	});
	if (req.method === "HEAD") return res.end();
	createReadStream(path, { start, end }).pipe(res);
}

// The answer of api, a server's URL or a fetch handler, passed on as it streams. A page that
// reads slowly holds the server back, and one that closes closes it.
async function proxy(request, response, api) {
	const closed = new AbortController();
	response.on("close", () => closed.abort());
	const handler = typeof api === "function" ? api : undefined;
	try {
		const hasBody = !["GET", "HEAD"].includes(request.method);
		const asked = new Request(
			new URL(request.url, handler ? "https://check.localhost" : api),
			{
				method: request.method,
				signal: closed.signal,
				headers: Object.fromEntries(
					["range", "content-type"]
						.filter((name) => request.headers[name])
						.map((name) => [name, request.headers[name]]),
				),
				body: hasBody ? Readable.toWeb(request) : undefined,
				duplex: "half",
			},
		);
		const answer = await (handler ? handler(asked) : fetch(asked));
		const headers = handler
			? Object.fromEntries(answer.headers)
			: { "Content-Type": answer.headers.get("Content-Type") ?? "text/plain" };
		for (const name of ["Accept-Ranges", "Content-Range", "Content-Length"]) {
			if (!handler && answer.headers.has(name))
				headers[name] = answer.headers.get(name);
		}
		response.writeHead(answer.status, headers);
		if (!answer.body) return response.end();
		await pipeline(Readable.fromWeb(answer.body), response);
	} catch {
		response.destroy();
	}
}

// A TypeScript module of the UI as JavaScript, so a check page runs the UI's own code.
function serveModule(res, path) {
	let code;
	try {
		code = readFileSync(path, "utf8");
	} catch {
		return res.writeHead(404).end();
	}
	// Node warns that stripping types is experimental, which is no news to a check.
	const warn = process.emitWarning;
	process.emitWarning = () => {};
	try {
		code = stripTypeScriptTypes(code);
	} finally {
		process.emitWarning = warn;
	}
	res.writeHead(200, {
		"Content-Type": "text/javascript",
		"Cache-Control": "no-store",
	});
	res.end(code);
}

// WebKit in a small window that stays visible, floats, and never takes focus (wkrun.swift).
async function inWebKit(url, posted, temporaryFolder, limitS, script) {
	const wkrun = join(temporaryFolder, "wkrun");
	const scriptFile = join(temporaryFolder, "script.js");
	if (script) writeFileSync(scriptFile, script);
	try {
		await promisify(execFile)("swiftc", [
			join(import.meta.dirname, "wkrun.swift"),
			"-o",
			wkrun,
		]);
	} catch (e) {
		return {
			error: "wkrun.swift didn't build",
			log: lines(e.stderr || e.message),
		};
	}
	const log = [];
	const webkit = launch(wkrun, [
		url,
		String(limitS + 10),
		...(script ? [scriptFile] : []),
	]);
	webkit.stderr.on("data", (text) => log.push(...lines(text)));
	return outcome(webkit, posted, log, limitS);
}

// Headless Chrome, driven over its DevTools socket. Its log is what the page logged, since what
// Chrome itself prints is noise.
async function inChrome(url, posted, temporaryFolder, limitS, script) {
	const log = [];
	const chrome = launch(CHROME, [
		"--headless",
		"--mute-audio",
		"--remote-debugging-port=0",
		`--user-data-dir=${join(temporaryFolder, "chrome")}`,
		...(new URL(url).searchParams.has("tap")
			? ["--autoplay-policy=document-user-activation-required"]
			: []),
	]);
	try {
		const port = await new Promise((resolve, reject) => {
			let said = "";
			chrome.stderr.on("data", (text) => {
				said += text;
				const listening = /DevTools listening on ws:\/\/[^:]+:(\d+)\//.exec(
					said,
				);
				if (listening) resolve(listening[1]);
			});
			chrome.exited.then(() =>
				reject(new Error("Chrome exited before DevTools listened")),
			);
			setTimeout(
				() => reject(new Error("Chrome's DevTools didn't listen in 30 s")),
				30_000,
			).unref();
		});
		const endpoints = `http://127.0.0.1:${port}/json`;
		const newTab = async () =>
			(await fetch(`${endpoints}/new?about:blank`, { method: "PUT" })).json();
		const activate = (id) => fetch(`${endpoints}/activate/${id}`);
		const tab = await newTab();
		let cover;
		const setHidden = async (hidden) => {
			if (!hidden) return activate(tab.id);
			cover ??= await newTab();
			return activate(cover.id);
		};
		const send = await devtools(tab.webSocketDebuggerUrl, (event) => {
			const { name, payload } = event.params ?? {};
			if (event.method === "Runtime.bindingCalled" && name === "tap")
				return send("Runtime.evaluate", {
					expression: `document.querySelector(${JSON.stringify(payload)}).click()`,
					userGesture: true,
				});
			if (event.method === "Runtime.bindingCalled")
				return setHidden(payload === "true");
			const line = describe(event);
			if (line) log.push(line);
		});
		await send("Runtime.addBinding", { name: "setHidden" });
		await send("Runtime.addBinding", { name: "tap" });
		if (script) {
			await send("Page.enable");
			await send("Page.addScriptToEvaluateOnNewDocument", { source: script });
		}
		await send("Runtime.enable");
		await send("Log.enable");
		await send("Page.navigate", { url });
	} catch (e) {
		await stop(chrome);
		return { error: e.message, log };
	}
	return outcome(chrome, posted, log, limitS);
}

// A DevTools session on one tab: send(method, params) resolves with the answer; events go to onEvent.
async function devtools(socketUrl, onEvent) {
	const socket = new WebSocket(socketUrl);
	const answers = new Map();
	socket.addEventListener("message", ({ data }) => {
		const message = JSON.parse(data);
		if (message.id) answers.get(message.id)(message);
		else onEvent(message);
	});
	await once(socket, "open");
	let id = 0;
	return (method, params) =>
		new Promise((resolve) => {
			answers.set(++id, resolve);
			socket.send(JSON.stringify({ id, method, params }));
		});
}

function describe({ method, params }) {
	if (method === "Runtime.exceptionThrown") {
		return (
			params.exceptionDetails.exception?.description ??
			params.exceptionDetails.text
		);
	}
	if (method === "Runtime.consoleAPICalled") {
		return `console.${params.type}: ${params.args.map((arg) => arg.value ?? arg.description).join(" ")}`;
	}
	if (method === "Log.entryAdded")
		return `${params.entry.level}: ${params.entry.text} ${params.entry.url ?? ""}`;
}

function launch(command, args) {
	const engine = spawn(command, args, { stdio: ["ignore", "ignore", "pipe"] });
	engine.exited = once(engine, "exit");
	running.add(engine);
	engine.exited.then(() => running.delete(engine));
	engine.stderr.setEncoding("utf8");
	return engine;
}

// What the page posted, or why nothing came; the engine is stopped either way.
async function outcome(engine, posted, log, limitS) {
	const exited = engine.exited.then(([code]) => ({
		error: `exited with code ${code} before the page posted`,
	}));
	const late = sleep(
		limitS * 1000,
		{ error: `the page posted nothing in ${limitS} s` },
		{ ref: false },
	);
	try {
		return { ...(await Promise.race([posted, exited, late])), log };
	} finally {
		await stop(engine);
	}
}

async function stop(engine) {
	engine.kill();
	await engine.exited;
}

function lines(text = "") {
	return text.trimEnd().split("\n").filter(Boolean);
}
