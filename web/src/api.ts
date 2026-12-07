// Imports only types: web/checks/trimmer.html loads it through player.ts.
import type { Frames, Span } from "./marks.ts";
import type { Stretch } from "./retrimLabels.ts";
import type { Save } from "./saves.ts";
import type { ShareLink } from "./shareLinks.ts";

export type Moment = {
	title: string;
	length: number;
	sourceName?: string;
	created: string;
	sourcePath?: string;
	start: number;
	end: number;
	identity?: string;
	audioTrack?: number;
	links?: ShareLink[];
};

export type Opening = Stretch & { path: string };

export type Video = {
	name: string;
	path: string;
	size: number;
	sourceName: string;
	deletable?: boolean;
};

export type Listing = {
	folders: { name: string; path: string }[];
	videos: Video[];
};

export type YearStats = {
	years: number[];
	watchedSeconds: number;
	moments: number;
	plays: number;
	secondsPerPlay: number;
	loops: number;
	loopsPerPlay: number;
	daysWatched: number;
	days: number;
	wall: { title: string; plays: number; watchedSeconds: number }[];
	source: {
		name: string;
		plays: number;
		watchedSeconds: number;
		moments: string[];
		next: { name: string; plays: number; watchedSeconds: number }[];
	} | null;
	longestStay: {
		title: string;
		started: string;
		watchedSeconds: number;
		loops: number;
	} | null;
	when: { hour: number; weekday: string } | null;
	streak: { days: number; from: string; to: string; played: string[] } | null;
};

export type Expiry = "7d" | "30d" | "never";

export type Mount = {
	path: string;
	access: "read-only" | "writable" | "missing";
	want: "read-only" | "writable";
};

export async function send(url: string, options?: RequestInit) {
	const response = await fetch(url, options).catch((failure: Error) => {
		throw failure instanceof TypeError
			? new Error(
					"Moments can't be reached. Check the connection and try again.",
				)
			: failure;
	});
	if (!response.ok)
		throw Object.assign(
			new Error(
				(await response.text()).trim() ||
					`${response.status} ${response.statusText}`.trim(),
			),
			{ status: response.status },
		);
	return response;
}

export async function getJSON<Answer>(
	url: string,
	signal?: AbortSignal,
): Promise<Answer> {
	return (await send(url, { signal })).json();
}

export const listMoments = (signal?: AbortSignal) =>
	getJSON<Moment[]>("/api/moments", signal);

const momentUrl = (title: string) =>
	`/api/moments/${encodeURIComponent(title)}`;

export const posterUrl = (title: string, start?: number) =>
	`${momentUrl(title)}/poster${start === undefined ? "" : `?start=${start}`}`;

export const fileUrl = (title: string) => `${momentUrl(title)}/file`;

export const thumbnailUrl = (path: string, atSeconds: number) =>
	`/api/source/thumbnail?${new URLSearchParams({ path, at: atSeconds.toFixed(3) })}`;

export const retrimOpening = (title: string, signal?: AbortSignal) =>
	getJSON<Opening>(`${momentUrl(title)}/retrim`, signal);

export const retrimMoment = (title: string, retrimmed: Opening) =>
	send(`${momentUrl(title)}/retrim`, {
		method: "POST",
		headers: { "Content-Type": "application/json" },
		body: JSON.stringify(retrimmed),
	});

export const renameMoment = async (
	title: string,
	renamedTo: string,
): Promise<Moment> =>
	(
		await send(momentUrl(title), {
			method: "PATCH",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify({ title: renamedTo }),
		})
	).json();

export const deleteMoment = (title: string) =>
	send(momentUrl(title), { method: "DELETE" });

export const listSaves = (signal?: AbortSignal) =>
	getJSON<Save[]>("/api/saves", signal);

export const makeSave = async (sent: string): Promise<Save> =>
	(
		await send("/api/saves", {
			method: "POST",
			headers: { "Content-Type": "application/json" },
			body: sent,
		})
	).json();

export const retrySave = async (id: number): Promise<Save> =>
	(await send(`/api/saves/${id}/retry`, { method: "POST" })).json();

export const dismissSave = (id: number) =>
	send(`/api/saves/${id}`, { method: "DELETE" });

export const listSources = (
	asked: { path: string } | { q: string },
	signal?: AbortSignal,
) => getJSON<Listing>(`/api/sources?${new URLSearchParams(asked)}`, signal);

export const deleteSource = (path: string) =>
	send(`/api/sources?${new URLSearchParams({ path })}`, { method: "DELETE" });

export async function framesAround(
	path: string,
	spans: Span[],
	signal: AbortSignal,
): Promise<Frames> {
	const all = await Promise.all(
		spans.map(([at, to]) =>
			getJSON<Frames>(
				`/api/source/frames?${new URLSearchParams({ path, at: String(at), to: String(to) })}`,
				signal,
			),
		),
	);
	return {
		keyframes: all.flatMap((found) => found.keyframes),
		cleanEnds: all.flatMap((found) => found.cleanEnds),
	};
}

export const yearStats = (year: number, signal?: AbortSignal) =>
	getJSON<YearStats>(`/api/stats?year=${year}`, signal);

export const sharingSetUp = () => getJSON<{ setUp: boolean }>("/api/sharing");

export const makeLink = async (
	title: string,
	name: string,
	expiry: Expiry,
): Promise<ShareLink> =>
	(
		await send(`${momentUrl(title)}/links`, {
			method: "POST",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify({ name, expiry }),
		})
	).json();

export const listLinks = (title: string, signal?: AbortSignal) =>
	getJSON<ShareLink[]>(`${momentUrl(title)}/links`, signal);

const linkUrl = (title: string, token: string) =>
	`${momentUrl(title)}/links/${encodeURIComponent(token)}`;

export const retryLink = async (
	title: string,
	token: string,
): Promise<ShareLink> =>
	(await send(`${linkUrl(title, token)}/retry`, { method: "POST" })).json();

export const changeLink = async (
	title: string,
	token: string,
	fields: { name?: string; expiry?: Expiry },
): Promise<ShareLink> =>
	(
		await send(linkUrl(title, token), {
			method: "PATCH",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify(fields),
		})
	).json();

export const revokeLink = async (
	title: string,
	token: string,
): Promise<ShareLink> =>
	(await send(`${linkUrl(title, token)}/revoke`, { method: "POST" })).json();

export const dismissLink = (title: string, token: string) =>
	send(linkUrl(title, token), { method: "DELETE" });

export const listMounts = () => getJSON<Mount[]>("/api/mounts");
