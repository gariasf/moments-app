import { execFileSync } from "node:child_process";
import { setTimeout as sleep } from "node:timers/promises";
import { onUmbrel, runPage } from "./harness.mjs";

const SOURCE = "Downloads/metube/Stand-in VP9.webm";
const START_AT_SECONDS = 30;
const LENGTH_SECONDS = 12;
const PREFIX = "retrim-check";
const SAVES_TIMEOUT_SECONDS = 120;
const PASS_TIMEOUT_SECONDS = 150;
const FRAME_SECONDS = 0.05;
const FIRST_FRAME_SECONDS = 0.001;
const SAME_FRAME_DIFFERENCE = 2;

const url = process.argv[2];
if (!url) {
	console.log(
		"usage: node web/checks/retrim.mjs <the URL umbrel/host-run.sh start prints>",
	);
	process.exit(2);
}
const branch = execFileSync("git", ["rev-parse", "--abbrev-ref", "HEAD"], {
	encoding: "utf8",
}).trim();
const scratch = `/home/umbrel/moments-check/${branch}`;
const sourceFile = `'${scratch}/metube/${SOURCE.slice("Downloads/metube/".length)}'`;
const sourceAside = `'${scratch}/retrim-check-source.webm'`;
const api = async (path, request) => {
	const response = await fetch(new URL(`api/${path}`, url), request);
	if (!response.ok)
		throw new Error(`${response.status} ${(await response.text()).trim()}`);
	return response.status === 204 ? undefined : response.json();
};

const passes = [
	{ name: "Source there", prefix: `${PREFIX}-there` },
	{ name: "Source removed", prefix: `${PREFIX}-gone`, sourceRemoved: true },
];
const titles = passes.flatMap(({ prefix }) =>
	["webkit", "chrome"].map((engine) => `${prefix}-${engine}`),
);

onUmbrel(`rm -f ${scratch}/Moments/${PREFIX}-*.mp4`);
const framesAt = (at) =>
	api(`source/frames?${new URLSearchParams({ path: SOURCE, at })}`);
const startSeconds = Math.max(...(await framesAt(START_AT_SECONDS)).keyframes);
const endSeconds = Math.max(
	...(await framesAt(startSeconds + LENGTH_SECONDS)).cleanEnds,
);
for (const title of titles)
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
		titles.includes(title),
	);
	const failed = ours.find(({ state }) => state === "failed");
	if (failed) throw new Error(`the Save of ${failed.title}: ${failed.error}`);
	if (!ours.length) break;
	if (Date.now() > deadline)
		throw new Error(
			`Saves still on their way after ${SAVES_TIMEOUT_SECONDS} s`,
		);
}

const problems = [];
const run = (pass) =>
	runPage(
		`retrim.html?prefix=${pass.prefix}`,
		undefined,
		url,
		PASS_TIMEOUT_SECONDS,
	);
const results = [[passes[0], await run(passes[0])]];
onUmbrel(`mv ${sourceFile} ${sourceAside}`);
try {
	results.push([passes[1], await run(passes[1])]);
} finally {
	onUmbrel(`mv ${sourceAside} ${sourceFile}`);
}

for (const [pass, engines] of results) {
	for (const [engine, { error, log, results: [seen] = [] }] of Object.entries(
		engines,
	)) {
		const who = `${pass.name}, ${engine}`;
		if (error) {
			problems.push(
				`${who}: ${error}`,
				...log.slice(-10).map((line) => `  ${line}`),
			);
			continue;
		}
		const fromOwnFile = seen.opening.path.startsWith("Moments/");
		const askedLengthSeconds = seen.asked.end - seen.asked.start;
		const checks = [
			[
				fromOwnFile === Boolean(pass.sourceRemoved),
				`opened on ${seen.opening.path}`,
			],
			[
				seen.asked.start > seen.opening.start,
				`started at ${seen.asked.start} s, not after ${seen.opening.start} s`,
			],
			[
				seen.asked.end < seen.opening.end - FRAME_SECONDS,
				`ended at ${seen.asked.end} s, not before ${seen.opening.end} s`,
			],
			[
				[seen.lengthSeconds, seen.playedLengthSeconds].every(
					(lengthSeconds) =>
						Math.abs(lengthSeconds - askedLengthSeconds) <= FRAME_SECONDS,
				),
				`listed ${seen.lengthSeconds} s long, played ${seen.playedLengthSeconds} s, asked ${askedLengthSeconds.toFixed(3)} s`,
			],
			[
				Math.abs(seen.lengthSeconds - seen.oldLengthSeconds) > 1,
				`length ${seen.lengthSeconds} s, was ${seen.oldLengthSeconds} s`,
			],
			[
				seen.firstFrameSeconds <= FIRST_FRAME_SECONDS,
				`first frame played at ${seen.firstFrameSeconds} s`,
			],
			[
				seen.toPicked <= SAME_FRAME_DIFFERENCE &&
					seen.toPicked < seen.toOldFirst,
				`first frame ${seen.toPicked} from the still picked, ${seen.toOldFirst} from the old first`,
			],
			[
				!fromOwnFile || /trimmed off for good/.test(seen.confirmation ?? ""),
				`confirmation said ${seen.confirmation}`,
			],
		];
		for (const [passed, detail] of checks)
			if (!passed) problems.push(`${who}: ${detail}`);
		console.log(
			`${who}: ${seen.oldLengthSeconds} s → ${seen.lengthSeconds} s (played ${seen.playedLengthSeconds} s), from ${seen.opening.path === SOURCE ? "the Source" : "its own file"}, ${seen.opening.start}–${seen.opening.end} s → ${seen.asked.start}–${seen.asked.end} s; first frame at ${seen.firstFrameSeconds} s, ${seen.toPicked} from the still picked (${seen.toOldFirst} from the old first)${fromOwnFile ? "; confirmed" : ""}`,
		);
	}
}
if (problems.length) {
	console.log(`FAIL\n${problems.join("\n")}`);
	process.exitCode = 1;
} else {
	console.log(
		"pass: in both engines, a still picked and the end nudged with the keys re-trim the Moment, from its Source and, with the Source removed, from its own file after the confirmation; the server serves the new length, playing from the still picked",
	);
}
