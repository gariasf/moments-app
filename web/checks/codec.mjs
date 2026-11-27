// The codec check (#19): clips that FFmpeg 7.1.5 makes decode in WebKit and in headless Chrome on the
// Mac as #13's table says, and a Queue of three of them moves on at each `ended`, with each
// switch's time. usage: node web/checks/codec.mjs
import { makeMedia, runPage } from "./harness.mjs";

const VIDEO = "-f lavfi -i testsrc2=size=1280x720:rate=24";
const AUDIO = "-f lavfi -i sine=frequency=440:sample_rate=48000";

// How FFmpeg makes each clip, what ffprobe must read back from it, and where and how #13 says
// it fails.
const CLIPS = [
	{
		file: "h264-high.mp4",
		make: `${VIDEO} -c:v libx264 -profile:v high -pix_fmt yuv420p`,
		probe: "h264,High,avc1,yuv420p",
	},
	{
		file: "h264-high10.mp4",
		make: `${VIDEO} -c:v libx264 -profile:v high10 -pix_fmt yuv420p10le`,
		probe: "h264,High 10,avc1,yuv420p10le",
	},
	{
		file: "hevc-main10.mp4",
		make: `${VIDEO} -c:v libx265 -profile:v main10 -pix_fmt yuv420p10le -tag:v hvc1 -x265-params log-level=error`,
		probe: "hevc,Main 10,hvc1,yuv420p10le",
	},
	{
		file: "av1.mp4",
		make: `${VIDEO} -c:v libsvtav1 -preset 10 -pix_fmt yuv420p`,
		probe: "av1,Main,av01,yuv420p",
	},
	{
		file: "aac-2.0.m4a",
		make: `${AUDIO} -c:a aac -ch_layout stereo`,
		probe: "aac,LC,mp4a,2",
	},
	{
		file: "aac-5.1.m4a",
		make: `${AUDIO} -c:a aac -ch_layout 5.1`,
		probe: "aac,LC,mp4a,6",
	},
	{
		file: "opus-2.0.m4a",
		make: `${AUDIO} -c:a libopus -ch_layout stereo`,
		probe: "opus,unknown,Opus,2",
	},
	{
		file: "flac-2.0.m4a",
		make: `${AUDIO} -c:a flac -ch_layout stereo`,
		probe: "flac,unknown,fLaC,2",
	},
	{
		file: "ac3-5.1.m4a",
		make: `${AUDIO} -c:a ac3 -ch_layout 5.1`,
		probe: "ac3,unknown,ac-3,6",
		fails: { chrome: "MediaError 4" },
	},
	{
		file: "queue-h264-2.0.mp4",
		make: `${VIDEO} ${AUDIO} -c:v libx264 -pix_fmt yuv420p -c:a aac -ch_layout stereo`,
		probe: "h264,High,avc1,yuv420p aac,LC,mp4a,2",
		queue: true,
	},
	{
		file: "queue-h264-5.1.mp4",
		make: `${VIDEO} ${AUDIO} -c:v libx264 -pix_fmt yuv420p -c:a aac -ch_layout 5.1`,
		probe: "h264,High,avc1,yuv420p aac,LC,mp4a,6",
		queue: true,
	},
	{
		file: "queue-hevc-2.0.mp4",
		make: `${VIDEO} ${AUDIO} -c:v libx265 -pix_fmt yuv420p -tag:v hvc1 -x265-params log-level=error -c:a aac -ch_layout stereo`,
		probe: "hevc,Main,hvc1,yuv420p aac,LC,mp4a,2",
		queue: true,
	},
];
const QUEUE = CLIPS.filter(({ queue }) => queue).map(({ file }) => file);
const QUEUE_TIMEOUT_MS = 30_000;
const FIRST_FRAME_TOLERANCE_S = 0.001;

function makeClips() {
	const { folder, output } = makeMedia([
		...CLIPS.map(
			({ file, make }) =>
				`ffmpeg -nostdin -v error ${make} -t 2 -f mp4 ${file}`,
		),
		...CLIPS.map(
			({ file }) =>
				`echo "${file},$(ffprobe -v error -show_entries stream=codec_name,profile,codec_tag_string,pix_fmt,channels -of csv=p=0 ${file} | tr '\\n' ' ')"`,
		),
	]);
	// Side data, such as AC-3's, adds empty fields at the end of a stream's line.
	const probed = Object.fromEntries(
		output.split("\n").map((line) =>
			line
				.replace(/,+( |$)/g, "$1")
				.trimEnd()
				.split(/,(.*)/, 2),
		),
	);
	const wrong = CLIPS.filter(({ file, probe }) => probed[file] !== probe);
	for (const { file, probe } of wrong)
		console.log(`${file}: ffprobe reads "${probed[file]}", want "${probe}"`);
	if (wrong.length) process.exit(1);
	return folder;
}

const media = makeClips();
const engines = await runPage(
	`codec.html?clips=${CLIPS.map(({ file }) => file).join(",")}`,
	media,
);
const queued = await runPage(
	`queue.html?clips=${QUEUE.join(",")}&timeoutMs=${QUEUE_TIMEOUT_MS}`,
	media,
	undefined,
	QUEUE_TIMEOUT_MS / 1000 + 10,
);
const problems = [];
const notes = [];
for (const [engine, { error, log }] of [
	...Object.entries(engines),
	...Object.entries(queued).map(([engine, run]) => [`${engine} queue`, run]),
]) {
	if (error)
		problems.push(
			`${engine}: ${error}`,
			...log.slice(-10).map((line) => `  ${line}`),
		);
}
const names = Object.keys(engines);
const row = (cells) =>
	cells
		.map((cell) => cell.padEnd(20))
		.join(" ")
		.trimEnd();
console.log(row(["clip", ...names]));
for (const clip of CLIPS) {
	const cells = names.map((engine) => {
		const { error, results = [] } = engines[engine];
		const seen = results.find(({ file }) => file === clip.file);
		if (!seen) {
			if (!error) problems.push(`${engine} ${clip.file}: no result`);
			return "-";
		}
		const failure = clip.fails?.[engine];
		const asSaid = failure
			? seen.verdict === "fails" && seen.detail.startsWith(failure)
			: seen.verdict === "plays";
		const want = failure ? `fails with ${failure}` : "plays";
		if (!asSaid)
			problems.push(
				`${engine} ${clip.file}: ${seen.verdict}, want ${want}: ${seen.detail}`,
			);
		else if (failure)
			notes.push(`${engine} ${clip.file} fails as #13 says: ${seen.detail}`);
		return asSaid ? seen.verdict : `${seen.verdict}!`;
	});
	console.log(row([clip.file, ...cells]));
}
const switches = Object.entries(queued).map(([engine, { results = [] }]) => {
	for (const { to, firstTimeS } of results) {
		if (Math.abs(firstTimeS) > FIRST_FRAME_TOLERANCE_S)
			problems.push(`${engine} queue: ${to} starts at ${firstTimeS} s`);
	}
	return `${engine} ${results.map(({ to, gapMs, fromEndedMs }) => `${to.replace(/^queue-|\.mp4$/g, "")} ${gapMs}/${fromEndedMs}`).join(", ")}`;
});
console.log(
	`queue switches, ms between frames/from ended, to: ${switches.join(" · ")}`,
);
if (notes.length) console.log(notes.join("\n"));
if (problems.length) {
	console.log(`FAIL\n${problems.join("\n")}`);
	process.exitCode = 1;
} else {
	console.log(
		"pass: every clip as #13's table says, and the Queue moves on at each ended",
	);
}
