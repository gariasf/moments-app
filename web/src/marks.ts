import { clockOf } from "./format.ts";

export type Frames = { keyframes: number[]; cleanEnds: number[] };

export type Marks = {
	start: number | undefined;
	end: number | undefined;
	edge: "start" | "end";
	loop: boolean;
	note: string;
};

export const noMarks: Marks = {
	start: undefined,
	end: undefined,
	edge: "start",
	loop: false,
	note: "",
};

const START_BACK_SECONDS = 30;

export type Span = [from: number, to: number];

export function around(key: string, playhead: number): Span[] {
	const back = playhead - START_BACK_SECONDS;
	if (key === "i") return [[playhead, playhead]];
	if (key === "o")
		return [
			[playhead, playhead],
			[back, back],
		];
	return [];
}

export function press(
	marks: Marks,
	key: string,
	playhead: number,
	frames: Frames,
): Marks {
	switch (key) {
		case "i": {
			const start = startAt(frames, playhead);
			const end =
				marks.end !== undefined && marks.end >= start ? marks.end : undefined;
			return {
				start,
				end,
				edge: "start",
				loop: marks.loop && end !== undefined,
				note: backNote(playhead - start, "you pressed I"),
			};
		}
		case "o": {
			const end = atOrBefore(frames.cleanEnds, playhead);
			if (end === undefined) return marks;
			if (marks.start === undefined || marks.start > end)
				return {
					start: startAt(frames, playhead - START_BACK_SECONDS),
					end,
					edge: "end",
					loop: true,
					note: "",
				};
			return { ...marks, end, edge: "end", loop: true };
		}
		case "\\":
			if (marks.start === undefined || marks.end === undefined) return marks;
			return { ...marks, loop: !marks.loop };
		case "escape":
			return noMarks;
		case "tab":
			if (marks.start === undefined) return marks;
			return { ...marks, edge: marks.edge === "start" ? "end" : "start" };
	}
	return marks;
}

export function clear(marks: Marks, edge: Marks["edge"]): Marks {
	const other = edge === "start" ? "end" : "start";
	if (marks[other] === undefined) return noMarks;
	return {
		...marks,
		[edge]: undefined,
		edge: other,
		loop: false,
		note: edge === "start" ? "" : marks.note,
	};
}

export function typed(
	marks: Marks,
	edge: Marks["edge"],
	text: string,
	duration: number,
): number | string {
	const parts = text.trim().split(":");
	const last = parts[parts.length - 1];
	const earlier = parts.slice(0, -1);
	if (
		parts.length > 3 ||
		!/^\d+(\.\d+)?$/.test(last) ||
		earlier.some((part) => !/^\d+$/.test(part)) ||
		parts.slice(1).some((part) => Number(part) >= 60)
	)
		return "Type a time as 1:02:03.45, 2:03 or 123.4";
	const time = parts.reduce((total, part) => total * 60 + Number(part), 0);
	if (time > duration) return `The Source ends at ${clockOf(duration)}`;
	if (edge === "start" && marks.end !== undefined && time >= marks.end)
		return "The start must come before the end";
	if (edge === "end" && marks.start !== undefined && time <= marks.start)
		return "The end must come after the start";
	return time;
}

const TYPED_TO_SECONDS = 0.0099;

export function typedSpan(time: number): Span {
	return [time, time + TYPED_TO_SECONDS];
}

export function setAt(
	marks: Marks,
	edge: Marks["edge"],
	time: number,
	frames: Frames,
): Marks | string {
	const shown = time + TYPED_TO_SECONDS;
	if (edge === "start") {
		const start = startAt(frames, shown);
		if (marks.end !== undefined && start >= marks.end)
			return "The start must come before the end";
		return {
			...marks,
			start,
			edge,
			loop: marks.loop && marks.end !== undefined,
			note: backNote(time - start, "the time typed"),
		};
	}
	const end = atOrBefore(frames.cleanEnds, shown);
	if (end === undefined) return "No frame to end on at or before that";
	if (marks.start !== undefined && end <= marks.start)
		return "The end must come after the start";
	return { ...marks, end, edge, loop: marks.start !== undefined };
}

export type Nudge = { edge?: Marks["edge"]; by: -1 | 1; far?: boolean };

export const FAR_SECONDS = { start: 10, end: 1 };

// ponytail: a start can't nudge on past a keyframe gap over AHEAD_SECONDS.start; widen it when a Source has one.
const AHEAD_SECONDS = { start: 12, end: 2 };

export function span(marks: Marks, asked: Nudge): Span | undefined {
	const edge = asked.edge ?? marks.edge;
	const at = marks[edge];
	if (at === undefined) return undefined;
	if (asked.by < 0)
		return [asked.far ? at - FAR_SECONDS[edge] : at - 0.001, at];
	return [at, at + AHEAD_SECONDS[edge]];
}

export type Preview = { hold: number; play: number };

const LEAD_SECONDS = 2;

export function nudge(
	marks: Marks,
	{ edge = marks.edge, by, far }: Nudge,
	frames: Frames,
): { marks: Marks; preview?: Preview } {
	const at = marks[edge];
	if (at === undefined) return { marks };
	const { start = -Infinity, end = Infinity } = marks;
	const times = (edge === "start" ? frames.keyframes : frames.cleanEnds)
		.filter((time) => (by < 0 ? time < at : time > at))
		.filter((time) => (edge === "start" ? time < end : time > start))
		.sort((first, second) => first - second);
	if (!times.length) return { marks };
	const to = far
		? (atOrBefore(times, at + by * FAR_SECONDS[edge]) ?? times[0])
		: by < 0
			? times[times.length - 1]
			: times[0];
	const note = edge === "start" ? "" : marks.note;
	return {
		marks: { ...marks, [edge]: to, edge, note },
		preview: {
			hold: to,
			play: edge === "start" ? to : Math.max(start, to - LEAD_SECONDS),
		},
	};
}

export function seek(marks: Marks, playhead: number): Marks {
	const { start, end } = marks;
	const away =
		start === undefined ||
		end === undefined ||
		playhead < start ||
		playhead > end;
	return marks.loop && away ? { ...marks, loop: false } : marks;
}

export function isModified(
	keyPress: Pick<
		KeyboardEvent,
		"key" | "metaKey" | "ctrlKey" | "altKey" | "shiftKey"
	>,
) {
	const key = keyPress.key.toLowerCase();
	const arrowKey = key === "arrowleft" || key === "arrowright";
	// \ comes with ⌥ on a Spanish keyboard and ⌥⇧ on a German one, so Alt doesn't rule it out.
	return (
		keyPress.metaKey ||
		keyPress.ctrlKey ||
		(key !== "\\" && (keyPress.altKey || (keyPress.shiftKey && !arrowKey)))
	);
}

// A stored end is where its last frame stops showing; the end mark is that frame.
export const beforeEnd = (storedEnd: number) => storedEnd - 0.001;

export function lastFrame(frames: Frames, storedEnd: number) {
	return atOrBefore(frames.cleanEnds, beforeEnd(storedEnd));
}

// Must give what prefill in library.go gives.
export function prefill(name: string, start: number): string {
	return `${name} · ${clockOf(start)}`;
}

function backNote(back: number, from: string) {
	return back >= 0.05 ? `${back.toFixed(1)} s before ${from}` : "";
}

function startAt({ keyframes }: Frames, time: number) {
	return atOrBefore(keyframes, time) ?? Math.min(...keyframes);
}

function atOrBefore(times: number[], time: number) {
	const before = times.filter((candidate) => candidate <= time);
	return before.length ? Math.max(...before) : undefined;
}
