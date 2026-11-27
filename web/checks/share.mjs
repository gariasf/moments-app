// The share page check (#165): a live link's page, served by the Worker's own fetch handler over
// a bucket in memory holding a share copy, starts by itself without sound, loops, shows and hides
// its title and bar, takes a tap for sound, keeps its sound and Loop while hidden with the video
// paused as iOS pauses it, reports what played, and turns into the dead page, hidden, once its
// record is gone, in WebKit and in headless Chrome on the Mac, both muted.
// usage: node web/checks/share.mjs
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { MemoryBucket } from "../../worker/memory-bucket.js";
import worker from "../../worker/worker.js";
import { makeMedia, runPage } from "./harness.mjs";

const PROBE = "h264,High,avc1,yuv420p aac,LC,mp4a,2";
const TOLERANCE_SECONDS = 1;
const DAY_MS = 24 * 60 * 60 * 1000;
const PICTURE_IN_PICTURE_OFFERED = { webkit: false, chrome: true };

const { folder, output } = makeMedia([
	"ffmpeg -nostdin -v error -f lavfi -i testsrc2=size=1920x1080:rate=24 -f lavfi -i sine=frequency=440:sample_rate=48000 -t 4 -c:v libx264 -profile:v high -pix_fmt yuv420p -colorspace bt709 -color_primaries bt709 -color_trc bt709 -c:a aac -ac 2 -map_metadata -1 -fflags +bitexact -movflags +faststart copy.mp4",
	"ffmpeg -nostdin -v error -i copy.mp4 -frames:v 1 -vf scale=1200:-2 poster.jpg",
	"ffprobe -v error -show_entries stream=codec_name,profile,codec_tag_string,pix_fmt,channels -of csv=p=0 copy.mp4 | tr '\\n' ' '",
]);
const probed = output.replace(/,+( |$)/g, "$1").trimEnd();
if (probed !== PROBE) {
	console.log(`the share copy: ffprobe reads "${probed}", want "${PROBE}"`);
	process.exit(1);
}

const record = {
	...JSON.parse(
		readFileSync(
			new URL("../../worker/examples/record.json", import.meta.url),
			"utf8",
		),
	),
	expires: new Date(Date.now() + DAY_MS).toISOString(),
};
const tokens = { webkit: "w".repeat(26), chrome: "c".repeat(26) };
const bucket = new MemoryBucket();
bucket.put(`copies/${record.copy}.mp4`, readFileSync(join(folder, "copy.mp4")));
bucket.put(
	`copies/${record.copy}.jpg`,
	readFileSync(join(folder, "poster.jpg")),
);
for (const token of Object.values(tokens))
	bucket.put(`links/${token}`, JSON.stringify(record));

const runs = await runPage(
	"share?tap",
	undefined,
	(request) => {
		const { pathname, searchParams } = new URL(request.url);
		const token = tokens[searchParams.get("engine")];
		if (pathname === "/share")
			return new Response(null, {
				status: 302,
				headers: { Location: `/${token}?${searchParams}` },
			});
		if (pathname === "/forget") {
			bucket.delete(`links/${token}`);
			return new Response(null, { status: 204 });
		}
		return worker.fetch(request, { BUCKET: bucket });
	},
	90,
	readFileSync(join(import.meta.dirname, "share.js"), "utf8"),
);

const problems = [];
for (const [engine, token] of Object.entries(tokens)) {
	const { error, log, results } = runs[engine];
	if (error) {
		problems.push(
			`${engine}: ${error}`,
			...log.slice(-10).map((line) => `  ${line}`),
		);
		continue;
	}
	const {
		start,
		pictureInPictureButton,
		mediaSession,
		afterOpening,
		afterTap,
		shown,
		hiddenAgain,
		hidden,
		returned,
		dead,
	} = results;
	const counts = JSON.parse(bucket.text(`counts/${token}`) || "{}");
	const reportedSeconds = counts.watchedSeconds + counts.listenedSeconds;
	const found = [
		pictureInPictureButton !== PICTURE_IN_PICTURE_OFFERED[engine] &&
			`a Picture-in-Picture button ${pictureInPictureButton ? "shown" : "missing"} where the engine ${PICTURE_IN_PICTURE_OFFERED[engine] ? "offers" : "doesn't offer"} it`,
		mediaSession.title !== record.title &&
			`the media session's title is ${mediaSession.title}`,
		!mediaSession.artwork?.endsWith(`/${token}/poster.jpg`) &&
			`the media session's artwork is ${mediaSession.artwork}`,
		hidden.silent && "went silent while hidden",
		hidden.loops < 1 && `${hidden.loops} Loops while hidden, want 1 or more`,
		returned.paused && "paused once shown again",
		returned.muted && "muted once shown again",
		returned.soundPlaying && "its sound element still plays once shown again",
		!(Math.abs(counts.listenedSeconds - hidden.seconds) <= TOLERANCE_SECONDS) &&
			`${counts.listenedSeconds} s listened reported, ${hidden.seconds} s played hidden`,
		dead.soundPlaying && "its sound element plays on the dead page",
		!start.muted && "started with sound",
		start.startButton && "showed its play button instead of starting",
		!start.hint && "no hint to tap for sound",
		start.title !== 1 && `its title at opacity ${start.title} on opening`,
		start.bar !== 0 && `its bar at opacity ${start.bar} before a tap`,
		start.titleText !== record.title && `its title reads ${start.titleText}`,
		afterOpening.title !== 0 &&
			`its title at opacity ${afterOpening.title} after opening`,
		afterTap.muted && "still muted after a tap",
		afterTap.paused && "paused after the tap for sound",
		(shown.title !== 1 || shown.bar !== 1) &&
			`title and bar at opacity ${shown.title} and ${shown.bar} after a tap`,
		(hiddenAgain.title !== 0 || hiddenAgain.bar !== 0) &&
			`title and bar at opacity ${hiddenAgain.title} and ${hiddenAgain.bar} 4 s later`,
		results.loops < 2 && `${results.loops} Loops before the report`,
		counts.plays !== 1 && `${counts.plays} Plays reported, want 1`,
		!(Math.abs(reportedSeconds - results.playedSeconds) <= TOLERANCE_SECONDS) &&
			`${reportedSeconds} s reported, ${results.playedSeconds} s played`,
		counts.loops !== results.loops &&
			`${counts.loops} Loops reported, ${results.loops} watched`,
		!dead.sameBody && "didn't turn into the dead page",
		dead.title && `the dead page is titled ${dead.title}`,
	].filter(Boolean);
	problems.push(...found.map((problem) => `${engine}: ${problem}`));
	console.log(
		`${engine}: started ${start.muted ? "muted" : "with sound"}; sound ${afterTap.muted ? "off" : "on"} and ${afterTap.paused ? "paused" : "playing"} after a tap; hidden: ${hidden.silent ? "went silent" : "kept its sound"}, ${hidden.seconds.toFixed(3)} s in ${hidden.loops} Loops; shown again ${returned.paused ? "paused" : "playing"}; Picture-in-Picture button ${pictureInPictureButton}; played ${results.playedSeconds.toFixed(3)} s with ${results.loops} Loops watched, reported ${counts.plays} Play, ${reportedSeconds} s (${counts.watchedSeconds} watched, ${counts.listenedSeconds} listened) in ${counts.loops} Loops; dead page ${dead.seconds.toFixed(1)} s after the record went`,
	);
}
if (problems.length) {
	console.log(`FAIL\n${problems.join("\n")}`);
	process.exitCode = 1;
} else {
	console.log(
		"pass: the share page starts muted, loops, shows and hides its title and bar, takes a tap for sound, keeps its sound hidden, reports what played, and dies with its record while hidden, in both engines",
	);
}
