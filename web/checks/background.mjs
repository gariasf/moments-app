// usage: node web/checks/background.mjs <the URL umbrel/host-run.sh start prints>
import { execFileSync } from "node:child_process";
import { setTimeout as sleep } from "node:timers/promises";
import { onUmbrel, runPage } from "./harness.mjs";

const SOURCE = "Downloads/metube/Stand-in VP9.webm";
const START_SECONDS = 40;
const LENGTH_SECONDS = 3;
const PREFIX = "background-check-";
const SAVES_TIMEOUT_SECONDS = 120;
const PAGE_TIMEOUT_SECONDS = 90;
const HIDDEN_MS = 10_000;
const LOOPS_WHILE_HIDDEN = 2;
const MAX_AHEAD_SECONDS = 1.5;

const url = process.argv[2];
if (!url) {
	console.log(
		"usage: node web/checks/background.mjs <the URL umbrel/host-run.sh start prints>",
	);
	process.exit(2);
}
const branch = execFileSync("git", ["rev-parse", "--abbrev-ref", "HEAD"], {
	encoding: "utf8",
}).trim();
const api = async (path, init) => {
	const response = await fetch(new URL(`api/${path}`, url), init);
	if (!response.ok)
		throw new Error(`${response.status} ${(await response.text()).trim()}`);
	return response.status === 204 ? undefined : response.json();
};

const engines = ["webkit", "chrome"];
const titles = Object.fromEntries(
	engines.map((engine) => [
		engine,
		[`${PREFIX}${engine}-1`, `${PREFIX}${engine}-2`],
	]),
);
onUmbrel(`rm -f /home/umbrel/moments-check/${branch}/Moments/${PREFIX}*.mp4`);
const framesAt = (at) =>
	api(`source/frames?${new URLSearchParams({ path: SOURCE, at })}`);
const startSeconds = Math.max(...(await framesAt(START_SECONDS)).keyframes);
const endSeconds = Math.max(
	...(await framesAt(startSeconds + LENGTH_SECONDS)).cleanEnds,
);
for (const title of Object.values(titles).flat())
	await api("saves", {
		method: "POST",
		body: JSON.stringify({
			path: SOURCE,
			start: startSeconds,
			end: endSeconds,
			title,
		}),
	});
for (
	const deadline = Date.now() + SAVES_TIMEOUT_SECONDS * 1000;
	;
	await sleep(1000)
) {
	const ours = (await api("saves")).filter(({ title }) =>
		title.startsWith(PREFIX),
	);
	const failed = ours.find(({ state }) => state === "failed");
	if (failed) throw new Error(`the Save of ${failed.title}: ${failed.error}`);
	if (!ours.length) break;
	if (Date.now() > deadline)
		throw new Error(
			`Saves still on their way after ${SAVES_TIMEOUT_SECONDS} s`,
		);
}

const runs = await runPage(
	`background.html?${new URLSearchParams([
		["sound", ""],
		["hiddenMs", HIDDEN_MS],
		...engines.flatMap((engine) =>
			titles[engine].map((title) => [engine, title]),
		),
	])}`,
	undefined,
	url,
	PAGE_TIMEOUT_SECONDS,
);

const problems = [];
for (const engine of engines) {
	const { error, log, results } = runs[engine];
	if (error) {
		problems.push(
			`${engine}: ${error}`,
			...log.slice(-10).map((line) => `  ${line}`),
		);
		continue;
	}
	const [title, nextTitle] = titles[engine];
	const { single, queue } = results;
	const returnProblems = (what, returned) => [
		!returned.samePlayer && `${what}: the player was replaced while hidden`,
		returned.paused && `${what}: paused once shown again`,
		returned.muted && `${what}: muted once shown again`,
		returned.soundPlaying &&
			`${what}: its sound element still plays once shown again`,
		!(returned.aheadSeconds <= MAX_AHEAD_SECONDS) &&
			`${what}: shown again ${returned.aheadSeconds} s from where it was hidden, want ${MAX_AHEAD_SECONDS} s at most`,
	];
	const found = [
		results.muted && "the Moment played muted, want sound",
		single.silent && "single: went silent while hidden",
		single.loops < LOOPS_WHILE_HIDDEN &&
			`single: ${single.loops} Loops while hidden, want ${LOOPS_WHILE_HIDDEN} or more`,
		...returnProblems("single", single.returned),
		queue.silent && "Queue: went silent while hidden",
		queue.titles.join(" → ") !== `${title} → ${nextTitle}` &&
			`Queue: played ${queue.titles.join(" → ")} while hidden, want ${title} → ${nextTitle}`,
		...returnProblems("Queue", queue.returned),
		results.pictureInPictureButton !== results.pictureInPictureOffered &&
			`a Picture-in-Picture button ${results.pictureInPictureButton ? "shown" : "missing"} where the browser ${results.pictureInPictureOffered ? "offers" : "doesn't offer"} it`,
		results.sessionTitle !== title &&
			`the media session's title is ${results.sessionTitle}, want ${title}`,
		!results.sessionArtwork?.endsWith(
			`/api/moments/${encodeURIComponent(title)}/poster`,
		) && `the media session's artwork is ${results.sessionArtwork}`,
	].filter(Boolean);
	problems.push(...found.map((problem) => `${engine}: ${problem}`));
	const describe = ({ silent, returned }) =>
		`${silent ? "went silent" : "kept its sound"}; shown again ${returned.paused ? "paused" : "playing"}, ${returned.muted ? "muted" : "unmuted"}, ${returned.aheadSeconds.toFixed(2)} s on`;
	console.log(
		`${engine}: sound ${results.muted ? "off" : "on"}; hidden ${HIDDEN_MS / 1000} s: ${single.loops} Loops, ${describe(single)}; Queue hidden: ${queue.titles.join(" → ")}, ${describe(queue)}; Picture in Picture offered ${results.pictureInPictureOffered}, button ${results.pictureInPictureButton}; media session "${results.sessionTitle}"`,
	);
}
if (problems.length) {
	console.log(`FAIL\n${problems.join("\n")}`);
	process.exitCode = 1;
} else {
	console.log(
		"pass: with sound, a video paused as iOS pauses it on lock hands its sound on: the Moment loops, a Queue moves on, and the player comes back where it was, in both engines",
	);
}
