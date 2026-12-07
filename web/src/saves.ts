import type { Moment } from "./api.ts";
import type { Marks } from "./marks.ts";

export type Save = {
	id: number; // below 0: refused by the server, on the page only
	path: string;
	start: number;
	end: number;
	title: string;
	sourceName?: string;
	state: "waiting" | "saving" | "failed";
	error?: string;
	percent?: number;
	replaces?: string;
	answered?: number;
	sent?: string;
};

export function saveStatus(save: Save) {
	if (save.state === "failed")
		return save.sent ? `Save failed: ${save.error}` : save.error;
	return save.state === "saving" ? `Saving ${save.percent ?? 0}%` : "Waiting";
}

export function retrimBadge(save: Save) {
	if (save.state === "failed") return "Failed";
	return save.state === "saving" ? `${save.percent ?? 0}%` : "Waiting";
}

export function retrimStatus(save: Save) {
	const status =
		save.state === "saving"
			? `Re-trimming ${save.percent ?? 0}%`
			: "Re-trim waiting";
	return `${status} · plays as it was until then`;
}

export function anyOnItsWay(saves: Save[]) {
	return saves.some(
		(save) => save.state === "waiting" || save.state === "saving",
	);
}

export function afterPoll(shown: Save[], listed: Save[], askedAtMs: number) {
	const unlisted = (save: Save) =>
		!listed.some((other) => other.id === save.id);
	const pending = (save: Save) =>
		save.id < 0 || (save.answered ?? 0) > askedAtMs;
	return {
		saves: [
			...listed,
			...shown.filter((save) => unlisted(save) && pending(save)),
		],
		finished: shown.some((save) => unlisted(save) && !pending(save)),
	};
}

export type MomentFromHere = Moment & { last?: number };

type Made = {
	key: string;
	title: string;
	start: number;
	end: number;
	marks?: { start: number; end: number };
	save?: Save;
	length?: number;
};

export function madeFromSource(
	moments: MomentFromHere[],
	saves: Save[],
): Made[] {
	return [
		...moments.map((moment) => ({
			key: `moment ${moment.start} ${moment.end} ${moment.title}`,
			title: moment.title,
			start: moment.start,
			end: moment.end,
			length: moment.length,
			marks:
				moment.last === undefined
					? undefined
					: { start: moment.start, end: moment.last },
		})),
		...saves.map((save) => ({
			key: `save ${save.id}`,
			title: save.title,
			start: save.start,
			end: save.end,
			marks: { start: save.start, end: save.end },
			save,
		})),
	];
}

export function taken(
	made: Made[],
	{ start, end }: Pick<Marks, "start" | "end">,
) {
	return made.some(
		(item) => item.marks?.start === start && item.marks?.end === end,
	);
}
