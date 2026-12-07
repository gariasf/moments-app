import { execFileSync } from "node:child_process";
import { setTimeout as sleep } from "node:timers/promises";
import { onUmbrel, runPage } from "./harness.mjs";

const SOURCE = "Downloads/metube/Stand-in VP9.webm";
const PREFIX = "trimmer-screen-check";
const PAGE_TIMEOUT_SECONDS = 150;
const SAVES_TIMEOUT_SECONDS = 60;

const url = process.argv[2];
if (!url) {
	console.log(
		"usage: node web/checks/trimmer-screen.mjs <the URL umbrel/host-run.sh start prints>",
	);
	process.exit(2);
}
const branch = execFileSync("git", ["rev-parse", "--abbrev-ref", "HEAD"], {
	encoding: "utf8",
}).trim();
const removeMoments = () =>
	onUmbrel(
		`rm -f /home/umbrel/moments-check/${branch}/Moments/${PREFIX}-*.mp4`,
	);
const getJSON = async (path) => {
	const response = await fetch(new URL(`api/${path}`, url));
	if (!response.ok)
		throw new Error(`${response.status} ${(await response.text()).trim()}`);
	return response.json();
};
const clock = (seconds) => new Date(seconds * 1000).toISOString().slice(14, 22);

const problems = [];
removeMoments();
try {
	const { frameRate } = await getJSON(
		`source?${new URLSearchParams({ path: SOURCE })}`,
	);
	const frameSeconds = 1 / frameRate;
	const engines = await runPage(
		`trimmer-screen.html?${new URLSearchParams({ prefix: PREFIX, source: SOURCE, frameRate })}`,
		undefined,
		url,
		PAGE_TIMEOUT_SECONDS,
	);
	const moments = await getJSON("moments");
	for (const [engine, { error, log, results: [seen] = [] }] of Object.entries(
		engines,
	)) {
		if (error) {
			problems.push(
				`${engine}: ${error}`,
				...log.slice(-10).map((line) => `  ${line}`),
			);
			continue;
		}
		const save = seen.sent.at(-1);
		const frames = await getJSON(
			`source/frames?${new URLSearchParams({ path: SOURCE, at: save.start, to: save.end })}`,
		);
		const lengthSeconds = moments.find(
			(moment) => moment.title === seen.title,
		)?.length;
		const askedLengthSeconds = save.end + frameSeconds - save.start;
		const checks = [
			[
				seen.sentBeforeEnter === 0 && seen.sent.length === 1,
				`sent ${seen.sentBeforeEnter} Saves before Enter, ${seen.sent.length} in all`,
			],
			[
				save.path === SOURCE && save.title === seen.title,
				`sent ${save.path} as ${save.title}, not as ${seen.title}`,
			],
			[
				frames.keyframes.includes(save.start),
				`started at ${save.start} s, which is no keyframe`,
			],
			[
				frames.cleanEnds.includes(save.end),
				`ended at ${save.end} s, which is no clean end`,
			],
			[
				clock(save.start) === seen.shown.start &&
					clock(save.end) === seen.shown.end,
				`sent ${clock(save.start)}–${clock(save.end)}, showed ${seen.shown.start}–${seen.shown.end}`,
			],
			[
				Math.abs(lengthSeconds - askedLengthSeconds) <= frameSeconds,
				`listed ${lengthSeconds} s long, asked ${askedLengthSeconds.toFixed(3)} s`,
			],
		];
		for (const [passed, detail] of checks)
			if (!passed) problems.push(`${engine}: ${detail}`);
		console.log(
			`${engine}: showed ${seen.shown.start}–${seen.shown.end}, sent ${save.start}–${save.end} s as ${save.title}; listed ${lengthSeconds} s long`,
		);
	}
} finally {
	for (
		const deadline = Date.now() + SAVES_TIMEOUT_SECONDS * 1000;
		Date.now() < deadline;
		await sleep(1000)
	) {
		const saves = await getJSON("saves").catch(() => []);
		const onTheirWay = saves.filter(
			({ title, state }) => title.startsWith(PREFIX) && state !== "failed",
		);
		if (!onTheirWay.length) break;
	}
	removeMoments();
}
if (problems.length) {
	console.log(`FAIL\n${problems.join("\n")}`);
	process.exitCode = 1;
} else {
	console.log(
		"pass: in both engines, the Trimmer's screen opens the Source from its row, plays and seeks with the keys, marks with I and O, moves the start to the next keyframe and the end about a second earlier with Tab and an arrow, takes no Trimmer key pressed in the title field, and saves with Enter what it showed, a keyframe to a clean end; the Save shows in its list until its Moment is made, with the title typed and the length asked",
	);
}
