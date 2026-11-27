import assert from "node:assert/strict";
import { test } from "node:test";
import {
	beginPlay,
	deviceKind,
	type Play,
	reachEnd,
	report,
	seek,
	timeUpdate,
	type VideoClock,
	withOffset,
} from "./play.ts";

const lengthSeconds = 30;
const started = "2026-11-22T00:30:00.123+01:00";
type Page = Omit<VideoClock, "timeSeconds" | "durationSeconds">;
const visible: Page = {
	visible: true,
	muted: false,
	pictureInPicture: false,
	airPlay: false,
};
const hidden: Page = { ...visible, visible: false };
const hiddenMuted: Page = { ...hidden, muted: true };

const at = (timeSeconds: number, page = visible): VideoClock => ({
	...page,
	timeSeconds,
	durationSeconds: lengthSeconds,
});

function play(
	times: number[],
	continuing = beginPlay(at(times[0]), started, false),
	page = visible,
): Play {
	return times.reduce(
		(counted, timeSeconds) => timeUpdate(counted, at(timeSeconds, page)),
		continuing,
	);
}

test("seconds watched are the video's own time between its updates", () => {
	assert.equal(play([0, 0.25, 0.5, 0.75, 1]).watchedSeconds, 1);
});

test("paused and buffering time adds nothing", () => {
	assert.equal(play([0, 0.25, 0.5, 0.5, 0.5, 0.5, 0.75]).watchedSeconds, 0.75);
});

test("a part watched twice counts twice, and the seek back adds nothing", () => {
	const watchedToTen = play([0, 5, 10]);
	const soughtBack = seek(watchedToTen);
	const watched = play([4, 10], soughtBack);
	assert.equal(watched.watchedSeconds, 16);
	assert.equal(watched.loops, 0);
});

test("a seek forward adds nothing", () => {
	assert.equal(play([20, 21], seek(play([0, 5]))).watchedSeconds, 6);
});

test("a wrap from the end to the start is a Loop, its seconds watched", () => {
	const wrapped = play([0.25, 1], seek(play([0, 15, 29.75])));
	assert.equal(wrapped.loops, 1);
	assert.equal(wrapped.watchedSeconds, 31);
});

test("a wrap is a Loop when the browser tells of no seek", () => {
	assert.equal(play([0, 15, 29.75, 0.25]).loops, 1);
});

test("a seek back to the start from short of the end is no Loop", () => {
	const soughtToStart = play([0], seek(play([0, 15, 25])));
	assert.equal(soughtToStart.loops, 0);
	assert.equal(soughtToStart.watchedSeconds, 25);
});

test("a video without its length yet counts no Loop", () => {
	const lengthless = (timeSeconds: number) => ({
		...at(timeSeconds),
		durationSeconds: Number.NaN,
	});
	const counted = timeUpdate(
		timeUpdate(beginPlay(lengthless(0), started, false), lengthless(29.75)),
		lengthless(0.25),
	);
	assert.equal(counted.loops, 0);
	assert.equal(counted.watchedSeconds, 29.75);
});

test("seconds while the page is hidden with sound are listened, not watched", () => {
	const listened = play([5, 8], play([0, 5]), hidden);
	const shownAgain = play([8, 9], listened);
	assert.equal(shownAgain.watchedSeconds, 6);
	assert.equal(shownAgain.listenedSeconds, 3);
});

test("seconds while the page is hidden and muted are dropped", () => {
	const dropped = play([5, 8], play([0, 5]), hiddenMuted);
	const shownAgain = play([8, 9], dropped);
	assert.equal(shownAgain.watchedSeconds, 6);
	assert.equal(shownAgain.listenedSeconds, 0);
});

test("a muted Play on a visible page is watched", () => {
	const muted = play(
		[0, 5],
		beginPlay(at(0, { ...visible, muted: true }), started, false),
		{ ...visible, muted: true },
	);
	assert.equal(muted.watchedSeconds, 5);
});

test("a wrap while listened is no Loop, its seconds listened", () => {
	const listenedWrap = play([29.75, 0.25], play([0, 29.75]), hidden);
	assert.equal(listenedWrap.loops, 0);
	assert.equal(listenedWrap.watchedSeconds, 29.75);
	assert.equal(listenedWrap.listenedSeconds, 0.5);
});

for (const [name, page] of [
	["Picture in Picture", { ...hidden, pictureInPicture: true }],
	["AirPlay", { ...hiddenMuted, airPlay: true }],
] as const)
	test(`in ${name} on a hidden page, seconds are watched and a wrap is a Loop`, () => {
		const elsewhere = play([15, 29.75, 0.25, 5], play([0, 15]), page);
		assert.equal(elsewhere.watchedSeconds, 35);
		assert.equal(elsewhere.listenedSeconds, 0);
		assert.equal(elsewhere.loops, 1);
	});

const queued = (times: number[], page = visible) =>
	play(times, beginPlay(at(times[0], page), started, true), page);

test("a Play in a Queue that played to its end has 1 Loop, and is over", () => {
	const playedThrough = reachEnd(queued([0, 15, 29.75]), at(30));
	assert.equal(playedThrough.loops, 1);
	assert.equal(playedThrough.watchedSeconds, 30);
	assert.equal(playedThrough.ended, true);
});

test("a Play in a Queue that moved on before its end has 0 Loops", () => {
	const movedOn = queued([0, 15]);
	assert.equal(movedOn.loops, 0);
	assert.equal(movedOn.ended, false);
});

test("a Play in a Queue that ended while listened has 0 Loops", () => {
	const listenedThrough = reachEnd(
		queued([0, 15, 29.75], hidden),
		at(30, hidden),
	);
	assert.equal(listenedThrough.loops, 0);
	assert.equal(listenedThrough.listenedSeconds, 30);
});

test("a Queue of one lapping its Moment ends the Play with 1 Loop", () => {
	const lapped = queued([0, 15, 29.75, 0.25]);
	assert.equal(lapped.loops, 1);
	assert.equal(lapped.ended, true);
});

const userAgents = {
	iPhone:
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
	iPadAsMac:
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
	iPad: "Mozilla/5.0 (iPad; CPU OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
	macChrome:
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	windows:
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	android:
		"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
	linux:
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
};

test("the device kind is named from the browser, an iPad told from a Mac by touch", () => {
	assert.equal(deviceKind(userAgents.iPhone, 5), "iPhone");
	assert.equal(deviceKind(userAgents.iPadAsMac, 5), "iPad");
	assert.equal(deviceKind(userAgents.iPad, 5), "iPad");
	assert.equal(deviceKind(userAgents.iPadAsMac, 0), "Mac");
	assert.equal(deviceKind(userAgents.macChrome, 0), "Mac");
	assert.equal(deviceKind(userAgents.windows, 0), "Windows");
	assert.equal(deviceKind(userAgents.android, 5), "Android");
	assert.equal(deviceKind(userAgents.linux, 0), "other");
});

test("a Play's start is written on the device's clock with its UTC offset", (context) => {
	const zone = process.env.TZ;
	context.after(() => {
		if (zone === undefined) delete process.env.TZ;
		else process.env.TZ = zone;
	});
	const instant = new Date(Date.UTC(2026, 10, 21, 23, 30, 0, 123));
	process.env.TZ = "Europe/Madrid";
	assert.equal(withOffset(instant), "2026-11-22T00:30:00.123+01:00");
	process.env.TZ = "America/St_Johns";
	assert.equal(withOffset(instant), "2026-11-21T20:00:00.123-03:30");
	process.env.TZ = "UTC";
	assert.equal(withOffset(instant), "2026-11-21T23:30:00.123+00:00");
});

test("a report carries the Play's totals so far and what it's of", () => {
	const counted = play([0.25, 2.3334], seek(play([0, 15, 29.75])));
	assert.deepEqual(
		report(
			counted,
			{
				identity: "2026-11-21T15:41:00.285305Z",
				title: "Rain on the roof",
				sourceName: "Some Film (2019)",
			},
			"Mac",
		),
		{
			moment: "2026-11-21T15:41:00.285305Z",
			started: "2026-11-22T00:30:00.123+01:00",
			watched_s: 32.333,
			listened_s: 0,
			loops: 1,
			queue: false,
			title: "Rain on the roof",
			source: "Some Film (2019)",
			device: "Mac",
		},
	);
});

test("a report of a Play in a Queue says so, with its seconds listened", () => {
	const listenedInQueue = play([5, 7.5], queued([0, 5]), hidden);
	const { queue, watched_s, listened_s } = report(
		listenedInQueue,
		{ identity: "2026-11-21T15:41:00.285305Z", title: "Rain on the roof" },
		"iPhone",
	);
	assert.deepEqual(
		{ queue, watched_s, listened_s },
		{
			queue: true,
			watched_s: 5,
			listened_s: 2.5,
		},
	);
});
