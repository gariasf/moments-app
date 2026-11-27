export type Stretch = { start: number; end: number };

const UNMOVED_SECONDS = 0.001;

const moved = (from: number, to: number) =>
	Math.abs(to - from) >= UNMOVED_SECONDS;

export function distance(from: number, to: number) {
	if (!moved(from, to)) return "as it was";
	const seconds = Math.abs(to - from);
	const shown = Number(seconds.toFixed(seconds < 1 ? 2 : 1));
	return `${shown} s ${to < from ? "earlier" : "later"}`;
}

export function retrimLabels(old: Stretch, now: Stretch) {
	return {
		start: distance(old.start, now.start),
		end: distance(old.end, now.end),
		moved: moved(old.start, now.start) || moved(old.end, now.end),
		length: now.end - now.start,
		trimmedOffSeconds: old.end - old.start - (now.end - now.start),
	};
}
