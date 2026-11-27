export type Screen = "library" | "trimmer" | "stats" | "retrim";

export type Address = {
	screen: Screen;
	moment?: string;
	year?: number;
	title?: string;
};

const screens: Screen[] = ["library", "trimmer", "stats", "retrim"];

export function urlOf({ screen, moment, year, title }: Address) {
	const query = new URLSearchParams();
	if (screen !== "library") query.set("screen", screen);
	if (title !== undefined) query.set("title", title);
	if (moment !== undefined) query.set("moment", moment);
	if (year !== undefined) query.set("year", String(year));
	const queryString = query.toString();
	return queryString ? `/?${queryString}` : "/";
}

export function readAddress(search: string): Address {
	const query = new URLSearchParams(search);
	const moment = query.get("moment");
	const title = query.get("title");
	const named =
		screens.find((screen) => screen === query.get("screen")) ?? "library";
	const screen = named === "retrim" && !title ? "library" : named;
	const year = Number(query.get("year"));
	return {
		screen,
		...(screen === "retrim" && title ? { title } : {}),
		...(moment ? { moment } : {}),
		...(screen === "stats" && Number.isInteger(year) && year > 0
			? { year }
			: {}),
	};
}
