import type { Moment } from "./api.ts";

type Audience = "watched" | "listened" | "dropped";

export type Play = {
	started: string;
	queue: boolean;
	watchedSeconds: number;
	listenedSeconds: number;
	loops: number;
	ended: boolean;
	positionSeconds: number;
	audience: Audience;
	sought: boolean;
};

export type VideoClock = {
	timeSeconds: number;
	durationSeconds: number;
	visible: boolean;
	muted: boolean;
	pictureInPicture: boolean;
	airPlay: boolean;
};

export type MomentElement = HTMLMediaElement & {
	webkitPresentationMode?: string;
	webkitCurrentPlaybackTargetIsWireless?: boolean;
};

export const clockOf = (
	element: MomentElement,
	page: Pick<Document, "hidden" | "pictureInPictureElement">,
): VideoClock => ({
	timeSeconds: element.currentTime,
	durationSeconds: element.duration,
	visible: !page.hidden,
	muted: element.muted,
	pictureInPicture:
		page.pictureInPictureElement === element ||
		element.webkitPresentationMode === "picture-in-picture",
	airPlay: element.webkitCurrentPlaybackTargetIsWireless === true,
});

const audienceOf = (clock: VideoClock): Audience =>
	clock.visible || clock.pictureInPicture || clock.airPlay
		? "watched"
		: clock.muted
			? "dropped"
			: "listened";

export const beginPlay = (
	clock: VideoClock,
	started: string,
	queue: boolean,
): Play => ({
	started,
	queue,
	watchedSeconds: 0,
	listenedSeconds: 0,
	loops: 0,
	ended: false,
	positionSeconds: clock.timeSeconds,
	audience: audienceOf(clock),
	sought: false,
});

// Must exceed the gap between time updates, up to 250 ms.
const wrapSlackSeconds = 1;

export function timeUpdate(play: Play, clock: VideoClock): Play {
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
		ended: play.queue && wrapped,
		positionSeconds: to,
		audience: audienceOf(clock),
		sought: false,
	};
}

export function tick(play: Play, clock: VideoClock, started: string) {
	const counted = timeUpdate(play, clock);
	return counted.ended
		? { ended: counted, counting: beginPlay(clock, started, play.queue) }
		: { counting: counted };
}

export function reachEnd(play: Play, clock: VideoClock): Play {
	const counted = timeUpdate(play, clock);
	return {
		...counted,
		loops: counted.loops + (play.audience === "watched" ? 1 : 0),
		ended: true,
	};
}

export const seek = (play: Play): Play => ({ ...play, sought: true });

export type DeviceKind =
	| "iPhone"
	| "iPad"
	| "Mac"
	| "Windows"
	| "Android"
	| "other";

export function deviceKind(
	userAgent: string,
	maxTouchPoints: number,
): DeviceKind {
	if (userAgent.includes("iPhone")) return "iPhone";
	if (userAgent.includes("iPad")) return "iPad";
	if (userAgent.includes("Android")) return "Android";
	if (userAgent.includes("Macintosh"))
		return maxTouchPoints > 1 ? "iPad" : "Mac";
	if (userAgent.includes("Windows")) return "Windows";
	return "other";
}

export function withOffset(instant: Date): string {
	const offsetMinutes = -instant.getTimezoneOffset();
	const local = new Date(instant.getTime() + offsetMinutes * 60_000)
		.toISOString()
		.slice(0, -1);
	const absoluteMinutes = Math.abs(offsetMinutes);
	const twoDigits = (count: number) => String(count).padStart(2, "0");
	return `${local}${offsetMinutes < 0 ? "-" : "+"}${twoDigits(Math.floor(absoluteMinutes / 60))}:${twoDigits(absoluteMinutes % 60)}`;
}

const roundedToMilliseconds = (seconds: number) =>
	Math.round(seconds * 1000) / 1000;

export function report(
	play: Play | undefined,
	moment: Pick<Moment, "title" | "sourceName" | "identity">,
	device: DeviceKind,
) {
	if (
		!play ||
		!moment.identity ||
		play.watchedSeconds + play.listenedSeconds + play.loops === 0
	)
		return undefined;
	return {
		moment: moment.identity,
		started: play.started,
		watched_s: roundedToMilliseconds(play.watchedSeconds),
		listened_s: roundedToMilliseconds(play.listenedSeconds),
		loops: play.loops,
		queue: play.queue,
		title: moment.title,
		source: moment.sourceName ?? "",
		device,
	};
}

export const queueIndexAfter = (
	index: number,
	offset: number,
	queueLength: number,
) => (index + offset + queueLength) % queueLength;
