export function formatLength(seconds: number) {
	return clockOf(Math.round(seconds));
}

export function clockOf(seconds: number) {
	const whole = Math.floor(Math.max(seconds, 0));
	const [hours, minutes, rest] = [
		Math.floor(whole / 3600),
		Math.floor(whole / 60) % 60,
		whole % 60,
	];
	const padded = (part: number) => String(part).padStart(2, "0");
	return `${hours ? `${hours}:${padded(minutes)}` : minutes}:${padded(rest)}`;
}

export function clock(seconds: number, duration: number, hundredths = false) {
	return new Date(seconds * 1000)
		.toISOString()
		.slice(duration < 3600 ? 14 : 11, hundredths ? 22 : 19);
}

export const plural = (count: number, word: string) =>
	`${count} ${word}${count === 1 ? "" : "s"}`;
