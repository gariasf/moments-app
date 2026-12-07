import { execFileSync } from "node:child_process";
import { setTimeout as sleep } from "node:timers/promises";
import { onUmbrel, runPage } from "./harness.mjs";

const SOURCE = "Downloads/metube/Stand-in VP9.webm";
const START_SECONDS = 10;
const LENGTH_SECONDS = 3;
const SAVES_TIMEOUT_SECONDS = 120;
const PAGE_TIMEOUT_SECONDS = 120;
const PREFIX = "play-check-";
const LOOPS_BEFORE_HIDING = 2;
const LOOPS_BEFORE_CLOSING = 3;
const HIDDEN_MS = 3000;
const TOLERANCE_SECONDS = 1;

const url = process.argv[2];
if (!url) {
	console.log(
		"usage: node web/checks/plays.mjs <the URL umbrel/host-run.sh start prints>",
	);
	process.exit(2);
}
const branch = execFileSync("git", ["rev-parse", "--abbrev-ref", "HEAD"], {
	encoding: "utf8",
}).trim();
const moments = `/home/umbrel/moments-check/${branch}/Moments`;
const api = async (path, request) => {
	const response = await fetch(new URL(`api/${path}`, url), request);
	if (!response.ok)
		throw new Error(`${response.status} ${(await response.text()).trim()}`);
	return response.status === 204 ? undefined : response.json();
};

const engines = ["webkit", "chrome"];
const titles = Object.fromEntries(
	engines.map((engine) => [engine, `${PREFIX}${engine}`]),
);
onUmbrel(`rm -f ${moments}/${PREFIX}*.mp4`);
const framesAt = (at) =>
	api(`source/frames?${new URLSearchParams({ path: SOURCE, at })}`);
const startSeconds = Math.max(...(await framesAt(START_SECONDS)).keyframes);
const endSeconds = Math.max(
	...(await framesAt(startSeconds + LENGTH_SECONDS)).cleanEnds,
);
for (const title of Object.values(titles))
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
	const checkSaves = (await api("saves")).filter(({ title }) =>
		title.startsWith(PREFIX),
	);
	const failed = checkSaves.find(({ state }) => state === "failed");
	if (failed)
		throw new Error(`the Save of ${failed.title} failed: ${failed.error}`);
	if (!checkSaves.length) break;
	if (Date.now() > deadline)
		throw new Error(
			`Saves still on their way after ${SAVES_TIMEOUT_SECONDS} s`,
		);
}
const library = await api("moments");
const identities = Object.fromEntries(
	engines.map((engine) => [
		engine,
		library.find(({ title }) => title === titles[engine])?.identity,
	]),
);

const runs = await runPage(
	`play.html?${new URLSearchParams({ ...titles, loopsBeforeHiding: LOOPS_BEFORE_HIDING, loopsBeforeClosing: LOOPS_BEFORE_CLOSING, hiddenMs: HIDDEN_MS })}`,
	undefined,
	url,
	PAGE_TIMEOUT_SECONDS,
);
const logged = onUmbrel(
	`cat ${moments}/.moments/plays.jsonl 2>/dev/null || true`,
)
	.split("\n")
	.filter(Boolean)
	.map((line) => JSON.parse(line));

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
	const lines = logged.filter(({ moment }) => moment === identities[engine]);
	const plays = new Set(lines.map(({ started }) => started));
	const last = lines.at(-1);
	const wallPlays = /(\d+) Plays?\b/.exec(results.wallTile)?.[1];
	const found = [
		plays.size !== 1 && `${plays.size} Plays logged, want 1`,
		lines.length !== 2 &&
			`${lines.length} reports logged, want 2: on hiding and on closing`,
		last &&
			Math.abs(last.watched_s - results.watchedSeconds) > TOLERANCE_SECONDS &&
			`${last.watched_s} s watched logged, ${results.watchedSeconds.toFixed(3)} s played`,
		last?.listened_s !== 0 && `${last?.listened_s} s listened logged, want 0`,
		last?.loops !== results.loops &&
			`${last?.loops} Loops logged, ${results.loops} played`,
		wallPlays !== "1" && `Stats shows ${wallPlays ?? "no"} Plays, want 1`,
	].filter(Boolean);
	problems.push(...found.map((problem) => `${engine}: ${problem}`));
	console.log(
		`${engine}: ${lines.length} reports of ${plays.size} Play; logged ${last?.watched_s} s watched, ${last?.listened_s} s listened, ${last?.loops} Loops; played ${results.watchedSeconds.toFixed(3)} s, ${results.loops} Loops; hidden ${HIDDEN_MS / 1000} s, video ${results.pausedWhileHidden ? "paused" : "kept playing"}; Stats: ${wallPlays} Play`,
	);
}
if (problems.length) {
	console.log(`FAIL\n${problems.join("\n")}`);
	process.exitCode = 1;
} else {
	console.log(
		"pass: a muted Play, looped, hidden and shown, is logged with what played and counted on Stats, in both engines",
	);
}
