// A pass prints no Source's path: its output goes into PRs.
import { execFileSync } from "node:child_process";
import { onUmbrel, runPage } from "./harness.mjs";

const SOURCE_SPAN_SECONDS = 10;
const FIRST_FRAME_MS = 1000;
const TOLERANCE_SECONDS = 2e-6;
const SEEK_MS = 1000;
const RATE = 2;
const PLAY_SECONDS = 8;
const LOOP_AT_SECONDS = 45;
const LOOP_LENGTH_SECONDS = 3;
const PASSES = 5;
const LIMIT_SECONDS_PER_SOURCE = 90;

const url = process.argv[2];
if (!url) {
	console.log(
		"usage: node web/checks/trimmer.mjs <the URL umbrel/host-run.sh start prints>",
	);
	process.exit(2);
}

const run = execFileSync("git", ["rev-parse", "--abbrev-ref", "HEAD"], {
	encoding: "utf8",
}).trim();

const sources = [];
const problems = [];
for (const line of onUmbrel(
	"cat /home/umbrel/moments-check/test-set.tsv",
).split("\n")) {
	const [path, traits] = line.split("\t");
	if (!traits || path.startsWith("#")) continue;
	const response = await fetch(
		new URL(`api/source?${new URLSearchParams({ path })}`, url),
	);
	const probe = response.ok ? await response.json() : {};
	if (!probe.codecs) {
		problems.push(
			`${traits}: the server won't play it: ${probe.cantPlay ?? response.status}`,
		);
		continue;
	}
	const [aheadAt, backAt] = [0.6, 0.3].map((share) => share * probe.duration);
	const packets = onUmbrel(
		`IFS= read -r run; IFS= read -r path; case $path in Downloads/metube/*) path=/home/umbrel/moments-check/$run/metube/\${path#Downloads/metube/} ;; *) path=$HOME/umbrel/home/$path ;; esac; exec ffprobe -v error -select_streams V:0 -read_intervals %+${SOURCE_SPAN_SECONDS + 15},${aheadAt}%${aheadAt + 12},${backAt}%${backAt + 12} -show_entries packet=pts_time,flags -of csv=p=0 "$path"`,
		`${run}\n${path}\n`,
	)
		.split("\n")
		.filter(Boolean)
		.map((packet) => packet.split(","))
		.map(([pts, flags]) => ({ time: Number(pts), key: flags.startsWith("K") }))
		.sort((first, second) => first.time - second.time);
	const times = packets.map(({ time }) => time);
	const lastOfGop = (time) => {
		const index = packets.findIndex(
			(packet) => packet.key && packet.time >= time + 1,
		);
		return index > 0 && { frame: times[index - 1], next: times[index] };
	};
	const [played, ahead, back] = [
		times[0] + SOURCE_SPAN_SECONDS / 2,
		aheadAt,
		backAt,
	].map(lastOfGop);
	if (!played || !ahead || !back) {
		problems.push(`${traits}: no frames to seek to`);
		continue;
	}
	const aim = ({ frame, next }) => ({ seek: (frame + next) / 2, want: frame });
	const seeks = [
		{ name: "inside the buffer", ...aim(played) },
		{ name: "a frame on", step: 1, want: played.next },
		{ name: "a frame back", step: -1, want: played.frame },
		{ name: "to 60%", ...aim(ahead) },
		{ name: "back to 30%", ...aim(back) },
		{
			name: "twice at once",
			seek: [aim(ahead).seek, aim(played).seek],
			want: played.frame,
		},
	];
	const timed = /H\.264.*AAC/.test(traits);
	const framesAt = async (at) => {
		const response = await fetch(
			new URL(`api/source/frames?${new URLSearchParams({ path, at })}`, url),
		);
		if (!response.ok)
			throw new Error(`${response.status} ${(await response.text()).trim()}`);
		return response.json();
	};
	let loop;
	try {
		const start = Math.max(
			...(await framesAt(times[0] + LOOP_AT_SECONDS)).keyframes,
		);
		const end = Math.max(
			...(await framesAt(start + LOOP_LENGTH_SECONDS)).cleanEnds,
		);
		if (!(end > start)) throw new Error(`no clean end after ${start} s`);
		loop = { start, end };
	} catch (error) {
		problems.push(
			`${traits}: no loop to mark ${LOOP_AT_SECONDS} s in: ${error.message}`,
		);
		continue;
	}
	sources.push({
		path,
		traits,
		codecs: probe.codecs,
		timed,
		times,
		seeks,
		loop,
	});
}
if (!sources.length) problems.push("the test set has no Source");

const engines = sources.length
	? await runPage(
			`trimmer.html?seconds=${SOURCE_SPAN_SECONDS}&rate=${RATE}&play=${PLAY_SECONDS}&passes=${PASSES}&sources=${encodeURIComponent(JSON.stringify(sources.map(({ path, seeks, loop }) => ({ path, seeks: seeks.map(({ seek, step }) => ({ seek, step })), loop }))))}`,
			undefined,
			url,
			sources.length * LIMIT_SECONDS_PER_SOURCE,
		)
	: {};
for (const [engine, { error, log }] of Object.entries(engines)) {
	if (error)
		problems.push(
			`${engine}: ${error}`,
			...log.slice(-10).map((line) => `  ${line}`),
		);
}
const atPacket = (times, time) =>
	times.some((packet) => Math.abs(packet - time) <= TOLERANCE_SECONDS);
const holds = Object.fromEntries(
	Object.keys(engines).map((engine) => [engine, []]),
);
for (const { path, traits, codecs, timed, times, seeks, loop } of sources) {
	const cells = Object.entries(engines).map(([engine, { results = [] }]) => {
		const seen = results.find((result) => result.path === path);
		if (!seen) return `${engine} -`;
		if (seen.problem) {
			problems.push(`${engine}, ${traits}: ${seen.problem}`);
			return `${engine} can't play`;
		}
		const { frames } = seen;
		const exact = frames.filter((time) => atPacket(times, time)).length;
		const firstFrameMs = Math.round(seen.firstFrameMs ?? Number.NaN);
		const fromStart = Math.abs(frames[0] - times[0]) <= TOLERANCE_SECONDS;
		const ok =
			frames.length &&
			exact === frames.length &&
			fromStart &&
			!(timed && firstFrameMs > FIRST_FRAME_MS);
		if (!ok)
			problems.push(
				`${engine}, ${traits}: ${exact} of ${frames.length} frames at a packet time, the first at ${frames[0]} s (the Source starts at ${times[0]} s), after ${firstFrameMs} ms`,
			);
		const who = `${engine}, ${traits}`;
		const held = loopHolds(who, loop, seen.loop);
		holds[engine].push(...held);
		return `${engine} ${exact}/${frames.length} frames, ${firstFrameMs} ms${ok ? "" : "!"}; ${seekCell(who, timed, seeks, seen)}; loop ${held.length} passes, held ${spread(held)} ms`;
	});
	console.log(`${traits}: ${codecs}\n  ${cells.join(" · ")}`);
}
console.log(
	`the loop's last frame held (min/median/max): ${Object.entries(holds)
		.map(
			([engine, held]) =>
				`${engine} ${spread(held)} ms over ${held.length} passes`,
		)
		.join(", ")}`,
);

function loopHolds(who, { start, end }, frames = []) {
	const near = (time, want) => Math.abs(time - want) <= TOLERANCE_SECONDS;
	const outside = frames.filter(
		([time]) =>
			time < start - TOLERANCE_SECONDS || time > end + TOLERANCE_SECONDS,
	);
	if (outside.length)
		problems.push(
			`${who}: ${outside.length} frames outside ${start} to ${end} s showed, the first at ${outside[0][0]} s`,
		);
	const held = [];
	for (const [index, [time, when]] of frames.entries()) {
		const [last, shown] = frames[index - 1] ?? [];
		if (index && time >= last) continue;
		if (near(time, start) && (!index || near(last, end))) {
			if (index) held.push(when - shown);
		} else
			problems.push(
				`${who}: a pass began on the frame at ${time} s${index ? `, after ${last} s` : ""}; want ${start} s${index ? `, after ${end} s` : ""}`,
			);
	}
	if (held.length < PASSES)
		problems.push(
			`${who}: the loop went back ${held.length} times; want ${PASSES}`,
		);
	return held;
}

function spread(numbers) {
	const sorted = numbers.toSorted((first, second) => first - second);
	return [sorted[0], sorted[sorted.length >> 1], sorted.at(-1)]
		.map((value) => (value === undefined ? "-" : Math.round(value)))
		.join("/");
}
function seekCell(
	who,
	timed,
	seeks,
	{ seeks: landed = [], speed = Number.NaN, stalls },
) {
	let on = 0;
	const streamedMs = [];
	for (const [index, { name, want }] of seeks.entries()) {
		const seen = landed[index] ?? {};
		const streams = seen.outside ? 1 : 0;
		if (
			Math.abs(seen.frame - want) <= TOLERANCE_SECONDS &&
			seen.streams === streams &&
			!(timed && seen.elapsedMs > SEEK_MS)
		)
			on++;
		else
			problems.push(
				`${who}, ${name}: ${seen.frame === undefined ? "no frame showed" : `showed the frame at ${seen.frame} s after ${Math.round(seen.elapsedMs)} ms, with ${seen.streams} new streams`}; want ${want} s, with ${streams}`,
			);
		if (streams)
			streamedMs.push(
				seen.frame === undefined ? "-" : Math.round(seen.elapsedMs),
			);
	}
	if (!(Math.abs(speed - RATE) <= RATE * 0.1))
		problems.push(`${who}: at ${RATE}× it played at ${speed.toFixed(2)}×`);
	if (stalls !== 0)
		problems.push(`${who}: at ${RATE}× it stalled ${stalls ?? "untold"} times`);
	return `seeks ${on}/${seeks.length}, ${streamedMs.join("/")} ms; ${speed.toFixed(2)}×, ${stalls} stalls`;
}

if (problems.length) {
	console.log(`FAIL\n${problems.join("\n")}`);
	process.exitCode = 1;
} else {
	console.log(
		`pass: every frame at the Source's own packet time, from its first; every seek on its frame, with a stream only\noutside the buffer; ${RATE}× within 10% with no stall; on H.264/AAC, the first frame within ${FIRST_FRAME_MS} ms, and seeks within ${SEEK_MS} ms;\nthe loop: ${PASSES} passes, each from the start's frame right after the end's, and no frame outside them`,
	);
}
