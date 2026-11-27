export type LinkState =
	| "preparing"
	| "uploading"
	| "waiting"
	| "live"
	| "stale"
	| "revoking"
	| "revoked"
	| "expired"
	| "failed";

export type ShareLink = {
	token: string;
	name?: string;
	made: string;
	expires: string | null;
	state: LinkState;
	percent?: number;
	address?: string;
	ended?: string;
	error?: string;
	counts?: ViewerCounts;
};

type ViewerCounts = {
	plays: number;
	watchedSeconds: number;
	loops: number;
	lastPlay: string | null;
};

export const ended = (link: Pick<ShareLink, "state">) =>
	link.state === "revoked" || link.state === "expired";

const shortDate = (at: string) =>
	new Date(at).toLocaleDateString("en-GB", { day: "numeric", month: "short" });

export const endedLast = <Link extends Pick<ShareLink, "state" | "ended">>(
	links: readonly Link[],
) => [
	...links.filter((link) => !ended(link)),
	...links
		.filter(ended)
		.sort(
			(first, second) =>
				Date.parse(second.ended ?? "") - Date.parse(first.ended ?? ""),
		),
];

export const onItsWay = (link: Pick<ShareLink, "state">) =>
	link.state === "preparing" ||
	link.state === "uploading" ||
	link.state === "waiting";

export function stateText(
	link: Pick<ShareLink, "state" | "percent" | "expires" | "ended">,
	now: Date,
) {
	switch (link.state) {
		case "preparing":
			return `Preparing ${link.percent ?? 0}%`;
		case "uploading":
			return `Uploading ${link.percent ?? 0}%`;
		case "waiting":
			return "Waiting to upload";
		case "live":
			return expiryText(link.expires, now);
		case "revoking":
			return "Revoking, still live";
		case "revoked":
			return `Revoked ${shortDate(link.ended ?? "")}`;
		case "expired":
			return `Expired ${shortDate(link.ended ?? "")}`;
		case "failed":
			return "Failed";
		case "stale":
			return "Still plays the old trim";
	}
}

const DAY_MS = 86_400_000;

const startOfDay = (at: Date) =>
	new Date(at.getFullYear(), at.getMonth(), at.getDate()).getTime();

const daysApart = (from: Date, to: Date) =>
	Math.round((startOfDay(to) - startOfDay(from)) / DAY_MS);

function expiryText(expires: string | null, now: Date) {
	if (!expires) return "Never expires";
	const days = daysApart(now, new Date(expires));
	if (days <= 0) return "Expires today";
	return days === 1 ? "Expires tomorrow" : `Expires in ${days} days`;
}

export const plural = (count: number, word: string) =>
	`${count} ${word}${count === 1 ? "" : "s"}`;

function watchedText(seconds: number) {
	if (Math.round(seconds) < 60) return `${Math.round(seconds)} s`;
	const minutes = Math.round(seconds / 60);
	return minutes < 60
		? `${minutes} min`
		: `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

function lastPlayText(lastPlay: string, now: Date) {
	const days = daysApart(new Date(lastPlay), now);
	if (days <= 0) return "today";
	if (days === 1) return "yesterday";
	return days < 7 ? `${days} days ago` : shortDate(lastPlay);
}

export function countsText(
	link: Pick<ShareLink, "state" | "counts">,
	now: Date,
) {
	const counts = link.counts;
	if (!counts?.plays) return ended(link) ? "Never played" : "Not played yet";
	return [
		plural(counts.plays, "Play"),
		watchedText(counts.watchedSeconds),
		plural(counts.loops, "Loop"),
		...(counts.lastPlay ? [lastPlayText(counts.lastPlay, now)] : []),
	].join(" · ");
}

export const linkName = (link: Pick<ShareLink, "name" | "made">) =>
	link.name || `Made ${shortDate(link.made)}`;

const plays = (link: Pick<ShareLink, "state">) =>
	link.state === "live" || link.state === "stale";

export const liveLinks = <Link extends Pick<ShareLink, "state">>(
	links: readonly Link[],
) => links.filter(plays);

export function endsText(live: readonly Pick<ShareLink, "name" | "made">[]) {
	const stops = live.length === 1 ? "stops" : "stop";
	return `${plural(live.length, "share link")} ${stops} working: ${live.map(linkName).join(", ")}.`;
}

export function tileShare(links: readonly ShareLink[]): {
	mark?: "failed" | "onItsWay" | "live";
	line?: { text: string; failed?: ShareLink[]; dismissable?: boolean };
} {
	const failed = links.filter((link) => link.state === "failed");
	if (failed.length > 0)
		return {
			mark: "failed",
			line: { text: "Share link failed", failed, dismissable: true },
		};
	const stale = links.find((link) => link.state === "stale");
	if (stale)
		return {
			mark: "failed",
			line: { text: "Share copy failed · plays the old trim", failed: [stale] },
		};
	const onItsWayLink = links.find(onItsWay);
	if (onItsWayLink)
		return {
			mark: "onItsWay",
			line: {
				text: `Share link: ${stateText(onItsWayLink, new Date()).toLowerCase()}`,
			},
		};
	return { mark: links.some(plays) ? "live" : undefined, line: undefined };
}
