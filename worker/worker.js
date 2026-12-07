const STYLE = [
	"*{box-sizing:border-box;margin:0}",
	"[hidden]{display:none!important}",
	"html,body{height:100%;background:#000;color:#fff}",
	"body{display:grid;place-items:center;font:16px/1.4 system-ui,sans-serif;-webkit-tap-highlight-color:transparent}",
	"button{font:inherit;color:inherit;background:none;border:0;padding:0;cursor:pointer}",
	"svg{display:block;width:24px;height:24px;fill:currentColor}",
	".stage{position:fixed;inset:0;overflow:hidden;background:#000}",
	"video{display:block;width:100%;height:100%;object-fit:contain}",
	'h1{font:400 clamp(1.5rem,5vw,2.25rem)/1.15 "Young Serif",Georgia,serif;text-wrap:balance}',
	".caption{position:absolute;inset:auto 0 0 0;padding:72px calc(20px + env(safe-area-inset-right)) calc(64px + env(safe-area-inset-bottom)) calc(20px + env(safe-area-inset-left));background:linear-gradient(transparent,rgb(0 0 0/.8));opacity:0;transition:opacity .5s;pointer-events:none}",
	".opening .caption,.showing .caption{opacity:1}",
	".start{position:absolute;inset:0;margin:auto;width:72px;height:72px;border-radius:50%;display:grid;place-items:center;background:rgb(0 0 0/.55);backdrop-filter:blur(12px);-webkit-backdrop-filter:blur(12px)}",
	".start svg{width:36px;height:36px}",
	".hint{position:absolute;left:calc(16px + env(safe-area-inset-left));bottom:calc(16px + env(safe-area-inset-bottom));display:flex;gap:8px;align-items:center;padding:8px 12px;border-radius:999px;background:rgb(0 0 0/.6);backdrop-filter:blur(12px);-webkit-backdrop-filter:blur(12px);font-size:.875rem;font-weight:600;white-space:nowrap}",
	".hint svg{width:18px;height:18px}",
	".controls{position:absolute;inset:auto 0 0 0;display:flex;align-items:center;gap:2px;padding:0 calc(8px + env(safe-area-inset-right)) env(safe-area-inset-bottom) calc(8px + env(safe-area-inset-left));opacity:0;transition:opacity .3s;pointer-events:none}",
	".stage:not(.listening) .controls{display:none}",
	".showing .controls{opacity:1;pointer-events:auto}",
	".controls button{flex:none;width:44px;height:44px;display:grid;place-items:center}",
	".controls input{flex:1;min-width:0;height:44px;accent-color:#fff}",
	".clock{padding:0 6px;font-size:.8125rem;font-variant-numeric:tabular-nums;white-space:nowrap}",
	".stage:not(.paused) .play-icon,.paused .pause-icon,.stage:not(.muted) .muted-icon,.muted .sound-icon{display:none}",
].join("");

const REPORT_LIMITS = { seconds: 120, loops: 120 };
const REPORT_LIMIT_BYTES = 1024;

// Runs in the Viewer's browser from its source text: it may use no name from this module.
export function countedPlay(play, clock) {
	const audience =
		clock.visible || clock.pictureInPicture || clock.airPlay
			? "watched"
			: clock.muted
				? "dropped"
				: "listened";
	if (!play)
		return {
			plays: 1,
			watchedSeconds: 0,
			listenedSeconds: 0,
			loops: 0,
			positionSeconds: clock.timeSeconds,
			audience,
			sought: false,
		};
	// Must exceed the gap between time updates, up to 250 ms.
	const wrapSlackSeconds = 1;
	const from = play.positionSeconds;
	const to = clock.timeSeconds;
	const jumped = play.sought || to < from;
	const wrapped =
		jumped &&
		to < from &&
		from >= clock.durationSeconds - wrapSlackSeconds &&
		to <= wrapSlackSeconds;
	const movedSeconds = wrapped
		? clock.durationSeconds - from + to
		: jumped
			? 0
			: to - from;
	const watched = play.audience === "watched";
	return {
		...play,
		watchedSeconds: play.watchedSeconds + (watched ? movedSeconds : 0),
		listenedSeconds:
			play.listenedSeconds + (play.audience === "listened" ? movedSeconds : 0),
		loops: play.loops + (watched && wrapped ? 1 : 0),
		positionSeconds: to,
		audience,
		sought: false,
	};
}

// Runs in the Viewer's browser from its source text: it may use no name from this module.
function player(countedPlay, reportLimits) {
	const stage = document.querySelector(".stage");
	const video = stage.querySelector("video");
	const videoUrl = video.src;
	const sound = stage.querySelector("audio");
	const startButton = stage.querySelector(".start");
	const hint = stage.querySelector(".hint");
	const controls = stage.querySelector(".controls");
	const playButton = controls.querySelector(".play");
	const soundButton = controls.querySelector(".sound");
	const pictureInPictureButton = controls.querySelector(".picture-in-picture");
	const fullScreenButton = controls.querySelector(".full-screen");
	const scrubber = controls.querySelector("input");
	const clock = controls.querySelector(".clock");
	let hideTimer;
	let lastTimeSeconds = 0;
	let scrubbing = false;
	let unsent;
	let clockElement = video;
	let videoPausedAtMs = Number.NEGATIVE_INFINITY;
	let viewerPaused = false;

	const clockNow = () => ({
		timeSeconds: clockElement.currentTime,
		durationSeconds: video.duration,
		visible: !document.hidden,
		muted: clockElement.muted,
		pictureInPicture:
			document.pictureInPictureElement === video ||
			video.webkitPresentationMode === "picture-in-picture",
		airPlay: video.webkitCurrentPlaybackTargetIsWireless === true,
	});
	const audienceNow = () => countedPlay(undefined, clockNow()).audience;

	function count() {
		if (unsent) unsent = countedPlay(unsent, clockNow());
	}

	function sendReport() {
		count();
		if (!unsent) return;
		const rounded = (seconds) => Math.round(seconds * 1000) / 1000;
		// One second under the Worker's limit leaves room for rounding.
		const secondsLimit = reportLimits.seconds - 1;
		const watchedSeconds = rounded(
			Math.min(unsent.watchedSeconds, secondsLimit),
		);
		const added = {
			plays: unsent.plays,
			watchedSeconds,
			listenedSeconds: rounded(
				Math.min(unsent.listenedSeconds, secondsLimit - watchedSeconds),
			),
			loops: Math.min(unsent.loops, reportLimits.loops),
		};
		if (Object.values(added).every((number) => number === 0)) return;
		navigator.sendBeacon(`${location.pathname}/report`, JSON.stringify(added));
		Object.assign(unsent, {
			plays: 0,
			watchedSeconds: 0,
			listenedSeconds: 0,
			loops: 0,
		});
	}

	document.fonts.add(
		new FontFace("Young Serif", `url(${location.pathname}/heading.woff2)`),
	);
	setTimeout(() => stage.classList.remove("opening"), 5000);
	fullScreenButton.hidden =
		!document.fullscreenEnabled && !video.webkitEnterFullscreen;
	// A Home Screen web app has pictureInPictureEnabled true where Picture in Picture fails (WebKit bug 303885).
	pictureInPictureButton.hidden = !(video.webkitSupportsPresentationMode
		? video.webkitSupportsPresentationMode("picture-in-picture")
		: document.pictureInPictureEnabled);
	if (globalThis.MediaMetadata)
		navigator.mediaSession.metadata = new MediaMetadata({
			title: stage.querySelector("h1").textContent,
			artwork: [{ src: video.poster, type: "image/jpeg" }],
		});

	const clockText = (seconds) =>
		`${Math.floor(seconds / 60)}:${String(Math.floor(seconds % 60)).padStart(2, "0")}`;

	function show() {
		stage.classList.add("showing");
		clearTimeout(hideTimer);
		hideTimer = setTimeout(() => {
			if (!video.paused && !scrubbing) stage.classList.remove("showing");
		}, 3000);
	}

	function hide() {
		clearTimeout(hideTimer);
		stage.classList.remove("showing");
	}

	function followVisibility() {
		if (document.hidden) {
			// iOS may pause the video for the lock before the page hears it is hidden.
			const wasPlaying =
				!video.paused ||
				(!viewerPaused && performance.now() - videoPausedAtMs < 1000);
			if (clockElement === sound || !wasPlaying || audienceNow() !== "listened")
				return;
			count();
			sound.currentTime = video.currentTime;
			clockElement = sound;
			sound.play().catch(() => {
				clockElement = video;
				video.muted = false;
				video.play().catch(() => null);
			});
			video.pause();
			// WebKit's Now Playing prefers an unmuted <video>, paused or not, to the <audio>.
			video.muted = true;
		} else if (clockElement === sound) {
			count();
			clockElement = video;
			video.muted = false;
			video.currentTime = sound.currentTime;
			viewerPaused = sound.paused;
			if (sound.paused) video.pause();
			else video.play().catch(() => null);
			sound.pause();
		}
	}

	function turnDead() {
		for (const element of [video, sound]) {
			element.pause();
			element.removeAttribute("src");
			element.load();
		}
		document.querySelector("title")?.remove();
		const message = document.createElement("p");
		message.textContent = "This Moment is no longer shared.";
		document.body.replaceChildren(message);
	}

	async function checkServed() {
		const response = await fetch(videoUrl, {
			method: "HEAD",
			cache: "no-store",
		}).catch(() => null);
		if (response?.status === 404) turnDead();
	}

	function refresh() {
		stage.classList.toggle("paused", video.paused);
		stage.classList.toggle("muted", video.muted);
		playButton.setAttribute("aria-label", video.paused ? "Play" : "Pause");
		soundButton.setAttribute(
			"aria-label",
			video.muted ? "Sound on" : "Sound off",
		);
	}

	stage.addEventListener("click", (event) => {
		if (!stage.classList.contains("listening") || !startButton.hidden) {
			video.muted = false;
			sound.preload = "auto";
			sound.load();
			stage.classList.add("listening");
			hint.hidden = true;
			if (video.paused) video.play();
		} else if (event.target.closest(".controls")) show();
		else if (stage.classList.contains("showing")) hide();
		else show();
	});
	stage.addEventListener("pointermove", (event) => {
		if (event.pointerType === "mouse" && stage.classList.contains("listening"))
			show();
	});
	controls.addEventListener("focusin", show);

	playButton.addEventListener("click", () => {
		viewerPaused = !video.paused;
		if (viewerPaused) video.pause();
		else video.play();
	});
	soundButton.addEventListener("click", () => {
		video.muted = !video.muted;
	});
	pictureInPictureButton.addEventListener("click", () => {
		if (video.webkitSetPresentationMode)
			video.webkitSetPresentationMode(
				video.webkitPresentationMode === "picture-in-picture"
					? "inline"
					: "picture-in-picture",
			);
		else if (document.pictureInPictureElement) document.exitPictureInPicture();
		else video.requestPictureInPicture().catch(() => null);
	});
	fullScreenButton.addEventListener("click", () => {
		if (document.fullscreenElement) document.exitFullscreen();
		else if (document.fullscreenEnabled)
			stage.requestFullscreen().then(
				() => {
					if (video.videoWidth > video.videoHeight)
						screen.orientation?.lock?.("landscape").catch(() => null);
				},
				() => null,
			);
		else video.webkitEnterFullscreen();
	});
	scrubber.addEventListener("pointerdown", () => {
		scrubbing = true;
	});
	scrubber.addEventListener("change", () => {
		scrubbing = false;
		show();
	});
	scrubber.addEventListener("input", () => {
		show();
		if (video.duration)
			video.currentTime = (scrubber.value / 1000) * video.duration;
	});

	for (const name of ["play", "pause", "volumechange"])
		video.addEventListener(name, refresh);
	video.addEventListener("play", () => {
		if (stage.classList.contains("showing")) show();
	});
	video.addEventListener("playing", () => {
		startButton.hidden = true;
		if (unsent) return;
		unsent = countedPlay(undefined, clockNow());
		sendReport();
	});
	video.addEventListener("seeking", () => {
		if (unsent) unsent.sought = true;
	});
	video.addEventListener("pause", () => {
		videoPausedAtMs = performance.now();
	});
	for (const name of [
		"enterpictureinpicture",
		"leavepictureinpicture",
		"webkitpresentationmodechanged",
	])
		video.addEventListener(name, () => {
			count();
			followVisibility();
		});
	document.addEventListener("visibilitychange", () => {
		if (document.hidden) sendReport();
		else count();
		followVisibility();
	});
	addEventListener("pagehide", sendReport);
	setInterval(() => {
		if (!clockElement.paused) sendReport();
	}, 60_000);
	for (const element of [video, sound]) {
		element.addEventListener("error", checkServed);
		element.addEventListener("timeupdate", () => {
			if (element !== clockElement) return;
			count();
			if (element.currentTime + 1 < lastTimeSeconds) checkServed();
			lastTimeSeconds = element.currentTime;
			if (!scrubbing)
				scrubber.value = (element.currentTime / video.duration) * 1000 || 0;
			clock.textContent = `${clockText(element.currentTime)} / ${clockText(video.duration || 0)}`;
		});
	}

	video.play().then(
		() => {
			hint.hidden = !video.muted;
		},
		() => {
			startButton.hidden = false;
		},
	);
}

const SCRIPT = `(${player})(${countedPlay}, ${JSON.stringify(REPORT_LIMITS)})`;

// The SHA-256 of SCRIPT and of STYLE: change each with its source, or the page loses it.
const SCRIPT_HASH = "sha256-1D5dEbece1kOUggg4DOtYPE6+rKX6ThtHUc0HU71YH4=";
const STYLE_HASH = "sha256-Sf+Ot0Z6dIDmWN+M8Ef6bGkFPxXlMVtSIPGnEulcSlc=";

const CONTENT_SECURITY_POLICY = [
	"default-src 'none'",
	"media-src 'self'",
	"img-src 'self'",
	"font-src 'self'",
	"connect-src 'self'",
	`script-src '${SCRIPT_HASH}'`,
	`style-src '${STYLE_HASH}'`,
	"frame-ancestors 'none'",
	"base-uri 'none'",
	"form-action 'none'",
].join("; ");

const HEAD = `<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">`;

function icon(name, path) {
	return `<svg class="${name}-icon" viewBox="0 0 24 24" aria-hidden="true"><path d="${path}"/></svg>`;
}

const PLAY_ICON = icon("play", "M8 5v14l11-7z");
const PAUSE_ICON = icon("pause", "M6 5h4v14H6zm8 0h4v14h-4z");
const SOUND_ICON = icon(
	"sound",
	"M3 9v6h4l5 5V4L7 9H3zm13.5 3a4.5 4.5 0 0 0-2.5-4v8a4.5 4.5 0 0 0 2.5-4zM14 3.2v2.1a7 7 0 0 1 0 13.4v2.1a9 9 0 0 0 0-17.6z",
);
const MUTED_ICON = icon(
	"muted",
	"M3 9v6h4l5 5V4L7 9H3zm18.3-.3-1.4-1.4L17 10.2l-2.9-2.9-1.4 1.4 2.9 2.9-2.9 2.9 1.4 1.4 2.9-2.9 2.9 2.9 1.4-1.4-2.9-2.9z",
);
const PICTURE_IN_PICTURE_ICON = icon(
	"picture-in-picture",
	"M19 11h-8v6h8zm4 8V5a2 2 0 0 0-2-2H3a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h18a2 2 0 0 0 2-2zm-2 0H3V5h18z",
);
const FULL_SCREEN_ICON = icon(
	"full-screen",
	"M5 5h5v2H7v3H5zm9 0h5v5h-2V7h-3zM5 14h2v3h3v2H5zm12 0h2v5h-5v-2h3z",
);
const DEAD_PAGE = `<!doctype html><html lang="en"><head>${HEAD}<style>${STYLE}</style></head><body><p>This Moment is no longer shared.</p></body></html>`;

const TOKEN_PATTERN = "[a-z2-7]{26,64}";
const PATH = new RegExp(
	`^/(${TOKEN_PATTERN})(?:/(video|poster\\.jpg|heading\\.woff2|report))?$`,
);
const COPY_NAME = new RegExp(`^${TOKEN_PATTERN}$`);

const ENTITIES = {
	"&": "&amp;",
	"<": "&lt;",
	">": "&gt;",
	'"': "&quot;",
	"'": "&#39;",
};

function escapeHtml(text) {
	return text.replace(/[&<>"']/g, (character) => ENTITIES[character]);
}

function respond(request, body, status, headers) {
	return new Response(request.method === "HEAD" ? null : body, {
		status,
		headers: {
			...headers,
			"X-Robots-Tag": "noindex, nofollow",
			"X-Content-Type-Options": "nosniff",
		},
	});
}

function htmlResponse(request, body, status) {
	return respond(request, body, status, {
		"Content-Type": "text/html; charset=utf-8",
		"Cache-Control": "no-store",
		"Referrer-Policy": "no-referrer",
		"Content-Security-Policy": CONTENT_SECURITY_POLICY,
	});
}

function deadPage(request) {
	return htmlResponse(request, DEAD_PAGE, 404);
}

function page(request, origin, token, title) {
	const escaped = escapeHtml(title);
	const preview = [
		["property", "og:title", escaped],
		["property", "og:description", "A Moment, on loop"],
		["property", "og:site_name", "Moments"],
		["property", "og:image", `${origin}/${token}/poster.jpg`],
		["name", "twitter:card", "summary_large_image"],
	]
		.map(
			([kind, name, content]) =>
				`<meta ${kind}="${name}" content="${content}">`,
		)
		.join("");
	const body = `<!doctype html><html lang="en"><head>${HEAD}<title>${escaped}</title>${preview}<style>${STYLE}</style></head><body><main class="stage opening paused muted"><video src="/${token}/video" poster="/${token}/poster.jpg" muted loop playsinline></video><audio src="/${token}/video" preload="none" loop></audio><div class="caption"><h1>${escaped}</h1></div><button class="start" aria-label="Play" hidden>${PLAY_ICON}</button><button class="hint" hidden>${MUTED_ICON}Tap for sound</button><div class="controls"><button class="play">${PLAY_ICON}${PAUSE_ICON}</button><input type="range" min="0" max="1000" value="0" aria-label="Position"><span class="clock">0:00 / 0:00</span><button class="sound">${MUTED_ICON}${SOUND_ICON}</button><button class="picture-in-picture" aria-label="Picture in Picture" hidden>${PICTURE_IN_PICTURE_ICON}</button><button class="full-screen" aria-label="Full screen">${FULL_SCREEN_ICON}</button></div></main><script>${SCRIPT}</script></body></html>`;
	return htmlResponse(request, body, 200);
}

async function liveRecord(bucket, token) {
	const stored = await bucket.get(`links/${token}`);
	if (!stored) return null;
	let record;
	try {
		record = await stored.json();
	} catch {
		return null;
	}
	if (
		typeof record?.title !== "string" ||
		typeof record.copy !== "string" ||
		!COPY_NAME.test(record.copy)
	)
		return null;
	if (record.expires != null && !(Date.parse(record.expires) > Date.now()))
		return null;
	return record;
}

const UNSATISFIABLE = "unsatisfiable";

function byteRange(header, size) {
	const match = /^bytes=(\d*)-(\d*)$/.exec(header ?? "");
	if (!match) return null;
	const [, firstText, lastText] = match;
	if (firstText === "" && lastText === "") return null;
	if (firstText === "") {
		const suffix = Number(lastText);
		return suffix === 0
			? UNSATISFIABLE
			: { first: Math.max(size - suffix, 0), last: size - 1 };
	}
	const first = Number(firstText);
	if (lastText !== "" && Number(lastText) < first) return null;
	if (first >= size) return UNSATISFIABLE;
	return {
		first,
		last: lastText === "" ? size - 1 : Math.min(Number(lastText), size - 1),
	};
}

async function video(request, bucket, key) {
	const object = await bucket.head(key);
	if (!object) return deadPage(request);
	const headers = {
		"Content-Type": "video/mp4",
		"Accept-Ranges": "bytes",
		"Cache-Control": "no-store",
	};
	const range = byteRange(request.headers.get("Range"), object.size);
	if (range === UNSATISFIABLE) {
		return respond(request, null, 416, {
			...headers,
			"Content-Range": `bytes */${object.size}`,
		});
	}
	const { first, last } = range ?? { first: 0, last: object.size - 1 };
	headers["Content-Length"] = String(last - first + 1);
	if (range) headers["Content-Range"] = `bytes ${first}-${last}/${object.size}`;
	const status = range ? 206 : 200;
	if (request.method === "HEAD") return respond(request, null, status, headers);
	const stored = await bucket.get(
		key,
		range ? { range: { offset: first, length: last - first + 1 } } : {},
	);
	if (!stored) return deadPage(request);
	return respond(request, stored.body, status, headers);
}

async function poster(request, bucket, key) {
	const stored =
		request.method === "HEAD" ? await bucket.head(key) : await bucket.get(key);
	if (!stored) return deadPage(request);
	return respond(request, stored.body, 200, {
		"Content-Type": "image/jpeg",
		"Content-Length": String(stored.size),
	});
}

const REPORT_FIELDS = ["plays", "watchedSeconds", "listenedSeconds", "loops"];

function parsedReport(bytes) {
	if (bytes.byteLength > REPORT_LIMIT_BYTES) return null;
	let report;
	try {
		report = JSON.parse(new TextDecoder().decode(bytes));
	} catch {
		return null;
	}
	const fits =
		REPORT_FIELDS.every(
			(field) => typeof report?.[field] === "number" && report[field] >= 0,
		) &&
		Number.isInteger(report.plays) &&
		Number.isInteger(report.loops) &&
		report.plays <= 1 &&
		report.watchedSeconds + report.listenedSeconds <= REPORT_LIMITS.seconds &&
		report.loops <= REPORT_LIMITS.loops;
	return fits ? report : null;
}

const roundedToMilliseconds = (seconds) => Math.round(seconds * 1000) / 1000;

async function addReport(bucket, key, report) {
	for (let attempt = 0; attempt <= 3; attempt++) {
		const stored = await bucket.get(key);
		let counts = {};
		if (stored) {
			try {
				counts = await stored.json();
			} catch {
				return;
			}
		}
		const total = {
			plays: (counts.plays ?? 0) + report.plays,
			watchedSeconds: roundedToMilliseconds(
				(counts.watchedSeconds ?? 0) + report.watchedSeconds,
			),
			listenedSeconds: roundedToMilliseconds(
				(counts.listenedSeconds ?? 0) + report.listenedSeconds,
			),
			loops: (counts.loops ?? 0) + report.loops,
			lastPlay:
				report.plays === 1
					? new Date().toISOString().replace(/\.\d+Z$/, "Z")
					: (counts.lastPlay ?? null),
		};
		const condition = stored
			? { "If-Match": stored.httpEtag }
			: { "If-None-Match": "*" };
		if (
			await bucket.put(key, JSON.stringify(total), {
				onlyIf: new Headers(condition),
			})
		)
			return;
	}
}

async function reportBody(request) {
	const reader = request.body?.getReader();
	const chunks = [];
	let lengthBytes = 0;
	while (reader && lengthBytes <= REPORT_LIMIT_BYTES) {
		const { done, value } = await reader.read();
		if (done) break;
		chunks.push(value);
		lengthBytes += value.byteLength;
	}
	if (lengthBytes > REPORT_LIMIT_BYTES) await reader.cancel();
	return new Blob(chunks).arrayBuffer();
}

async function takeReport(request, bucket, token) {
	const report = parsedReport(await reportBody(request));
	if (!report || !(await liveRecord(bucket, token))) return deadPage(request);
	await addReport(bucket, `counts/${token}`, report);
	return respond(request, null, 204, {});
}

let headingFaceBytes;

function headingFace(request) {
	headingFaceBytes ??= Uint8Array.from(atob(HEADING_FACE), (character) =>
		character.charCodeAt(0),
	);
	const bytes = headingFaceBytes;
	return respond(request, bytes, 200, {
		"Content-Type": "font/woff2",
		"Content-Length": String(bytes.length),
	});
}

export default {
	async fetch(request, environment) {
		const url = new URL(request.url);
		if (url.protocol === "http:") {
			url.protocol = "https:";
			return respond(request, null, 301, { Location: url.href });
		}
		const route = PATH.exec(url.pathname);
		const [, token, part] = route ?? [];
		if (part === "report" && request.method === "POST")
			return takeReport(request, environment.BUCKET, token);
		if (
			!route ||
			part === "report" ||
			(request.method !== "GET" && request.method !== "HEAD")
		)
			return deadPage(request);
		const record = await liveRecord(environment.BUCKET, token);
		if (!record) return deadPage(request);
		if (part === "video")
			return video(request, environment.BUCKET, `copies/${record.copy}.mp4`);
		if (part === "poster.jpg")
			return poster(request, environment.BUCKET, `copies/${record.copy}.jpg`);
		if (part === "heading.woff2") return headingFace(request);
		return page(request, url.origin, token, record.title);
	},
};

const HEADING_FACE =
	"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";
