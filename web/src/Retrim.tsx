import { cn } from "cn";
import { ChevronLeft, Pause, Play } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import {
	framesAround,
	type Opening,
	retrimMoment,
	retrimOpening,
	thumbnailUrl,
} from "./api";
import { clock, formatLength } from "./format";
import { KeyHint } from "./KeyHint";
import { useMarks, useSourcePlayback } from "./markedSource";
import {
	around,
	beforeEnd,
	isModified,
	lastFrame,
	type Marks,
	press,
	seek,
} from "./marks";
import { type Playback, toggle } from "./player";
import { distance, retrimLabels, type Stretch } from "./retrimLabels";
import { SeekBar } from "./SeekBar";
import { Toolbar } from "./Toolbar";
import { useTabTitle } from "./title";

const STRIP_SPAN_SECONDS = 45;
// The server reads an end within 1 ms of the stored end as unmoved, so a moved one goes 2 ms into its frame.
const INTO_END_FRAME_SECONDS = 0.002;

export function Retrim({
	title,
	onClose,
}: {
	title: string;
	onClose: () => void;
}) {
	useTabTitle(`${title} · Re-trim`);
	const [opening, setOpening] = useState<Opening & { lastFrame: number }>();
	const [problem, setProblem] = useState("");
	useEffect(() => {
		const stop = new AbortController();
		retrimOpening(title, stop.signal)
			.then(async (opened) => {
				const before = beforeEnd(opened.end);
				const frames = await framesAround(
					opened.path,
					[[before, before]],
					stop.signal,
				);
				setOpening({
					...opened,
					lastFrame: lastFrame(frames, opened.end) ?? before,
				});
			})
			.catch((error: Error) => {
				if (!stop.signal.aborted) setProblem(error.message);
			});
		return () => stop.abort();
	}, [title]);
	return (
		<div className="flex flex-1 flex-col">
			<Toolbar>
				<Button
					variant="ghost"
					size="icon"
					aria-label="Back to the Library"
					onClick={onClose}
				>
					<ChevronLeft />
				</Button>
				<h1 className="min-w-0 truncate font-heading text-lg">{title}</h1>
				<span className="shrink-0 text-muted-foreground text-sm">Re-trim</span>
			</Toolbar>
			<main className="mx-auto w-full min-w-0 max-w-5xl p-4 pb-6 md:p-5">
				{problem ? (
					<p role="alert" className="text-destructive text-sm">
						{problem}
					</p>
				) : opening ? (
					<RetrimPlayer
						title={title}
						path={opening.path}
						storedEnd={opening.end}
						old={{ start: opening.start, end: opening.lastFrame }}
						onDone={onClose}
					/>
				) : (
					<p className="text-muted-foreground text-sm">Opening…</p>
				)}
			</main>
		</div>
	);
}

function RetrimPlayer({
	title,
	path,
	storedEnd,
	old,
	onDone,
}: {
	title: string;
	path: string;
	storedEnd: number;
	old: Stretch;
	onDone: () => void;
}) {
	const [oldMarks] = useState<Marks>(() => ({
		...old,
		edge: "start",
		loop: true,
		note: "",
	}));
	const [confirming, setConfirming] = useState(false);
	const cancelConfirming = useCallback(() => setConfirming(false), []);
	const { video, videoProps, playback, problem, time, duration, paused } =
		useSourcePlayback(path);
	const { marks, latest, change, later, waiting, nudgeNow } = useMarks(
		path,
		playback,
		oldMarks,
		cancelConfirming,
	);
	const [sending, setSending] = useState(false);
	const [refusal, setRefusal] = useState("");
	const sourceGone = path.startsWith("Moments/");
	const shown = useRef(false);
	useEffect(() => {
		shown.current = true;
		return () => {
			shown.current = false;
		};
	}, []);

	useEffect(() => {
		const sought = (playing: Playback) =>
			change((current) => seek(current, playing.playhead()));
		const onKey = (event: KeyboardEvent) => {
			const [element, playing] = [video.current, playback.current];
			const key = event.key.toLowerCase();
			if (
				!element ||
				!playing ||
				isModified(event) ||
				!element.checkVisibility()
			)
				return;
			switch (key) {
				case " ":
					if (!event.repeat) toggle(element);
					break;
				case "j":
				case "l":
					playing.jump(key === "j" ? -10 : 10);
					sought(playing);
					break;
				case "arrowleft":
				case "arrowright":
					if (!event.repeat || !waiting())
						later((signal) =>
							nudgeNow(
								{ by: key === "arrowleft" ? -1 : 1, far: event.shiftKey },
								signal,
							),
						);
					break;
				case "escape":
					if (!event.repeat) later(async () => change(() => oldMarks));
					break;
				case "i":
				case "o":
				case "\\":
				case "tab": {
					if (event.repeat) break;
					const at = playing.playhead();
					later(async (signal) => {
						const frames = await framesAround(path, around(key, at), signal);
						change((current) => press(current, key, at, frames));
					});
					break;
				}
				default:
					return;
			}
			event.preventDefault();
			event.stopPropagation();
		};
		addEventListener("keydown", onKey, true);
		return () => removeEventListener("keydown", onKey, true);
	}, [path, change, oldMarks, later, waiting, nudgeNow, video, playback]);

	const pick = (keyframe: number) => {
		const current = latest.current;
		if (current.end !== undefined && keyframe >= current.end) return;
		change(() => ({ ...current, start: keyframe, edge: "start", note: "" }));
		if (current.loop) playback.current?.loop(keyframe, current.end);
		playback.current?.seek(keyframe + 0.001);
	};
	const { start, end } = marks;
	const whole = start !== undefined && end !== undefined;
	const labels = retrimLabels(old, {
		start: start ?? old.start,
		end: end ?? old.end,
	});
	const retrim = async () => {
		if (!whole) return;
		setSending(true);
		setRefusal("");
		try {
			await retrimMoment(title, {
				path,
				start,
				end: end === old.end ? storedEnd : end + INTO_END_FRAME_SECONDS,
			});
			if (shown.current) onDone();
		} catch (error) {
			setRefusal((error as Error).message);
			setSending(false);
			setConfirming(false);
		}
	};
	const playOrPause = paused ? "Play" : "Pause";
	return (
		<div className="flex min-w-0 flex-col gap-3">
			{problem && (
				<p
					role="alert"
					className="grid aspect-video place-items-center rounded-lg bg-muted p-6 text-center text-muted-foreground text-sm"
				>
					{problem}
				</p>
			)}
			<video
				{...videoProps}
				className="aspect-video max-h-[60svh] w-full rounded-lg bg-black"
			/>
			<div
				hidden={!!problem}
				className="flex min-w-0 flex-col gap-3 rounded-lg border bg-black/30 p-3"
			>
				<div className="flex items-center gap-3 text-xs tabular-nums">
					<Button
						variant="secondary"
						size="sm"
						aria-label={playOrPause}
						aria-keyshortcuts="Space"
						onClick={() => toggle(video.current)}
					>
						{paused ? <Play /> : <Pause />}
						<KeyHint>Space</KeyHint>
					</Button>
					<span className="font-semibold text-sm">
						{clock(time, duration, true)}
					</span>
					<span className="text-muted-foreground">
						/ {clock(duration, duration)}
					</span>
				</div>
				<SeekBar
					path={path}
					time={time}
					duration={duration}
					marks={marks}
					made={[]}
					was={old}
					onSeek={(to) => {
						playback.current?.seek(to);
						change((current) => seek(current, to));
					}}
				/>
				<div className="grid min-w-0 gap-3 text-xs lg:grid-cols-[minmax(0,1fr)_auto]">
					<StartStrip
						path={path}
						start={start}
						end={end}
						oldStart={old.start}
						duration={duration}
						selected={marks.edge === "start"}
						onPick={pick}
					/>
					<section
						aria-label="End"
						className={cn(
							"flex flex-col gap-1 rounded-md p-2 ring-1",
							marks.edge === "end" ? "ring-primary/60" : "ring-border",
						)}
					>
						<h2 className="font-semibold">
							Ends on{" "}
							<span className="font-normal text-muted-foreground">
								a frame: nudge it
							</span>{" "}
							<KeyHint>← →</KeyHint>
						</h2>
						<p className="font-semibold text-lg tabular-nums">
							{end === undefined ? "–" : clock(end, duration, true)}
						</p>
						<p className="text-muted-foreground">{labels.end}</p>
						<div className="flex flex-wrap gap-1">
							{(
								[
									[-1, true, "−1 s"],
									[-1, false, "−1 frame"],
									[1, false, "+1 frame"],
									[1, true, "+1 s"],
								] as const
							).map(([by, far, label]) => (
								<Button
									key={label}
									variant="secondary"
									size="xs"
									disabled={end === undefined}
									onClick={() =>
										later((signal) =>
											nudgeNow({ edge: "end", by, far }, signal),
										)
									}
								>
									{label}
								</Button>
							))}
						</div>
					</section>
				</div>
			</div>
			<div hidden={!!problem} className="flex flex-wrap items-center gap-3">
				{confirming ? (
					<>
						<p
							role="alert"
							className="min-w-0 flex-1 basis-48 text-amber-200 text-sm"
						>
							{labels.trimmedOffSeconds < 0.5
								? "Under a second"
								: formatLength(labels.trimmedOffSeconds)}{" "}
							is trimmed off for good: the Source is gone.
						</p>
						<div className="ml-auto flex gap-2">
							<Button
								variant="outline"
								disabled={sending}
								onClick={() => setConfirming(false)}
							>
								Keep trimming
							</Button>
							<Button variant="destructive" disabled={sending} onClick={retrim}>
								Trim for good
							</Button>
						</div>
					</>
				) : (
					<>
						<p
							role={refusal ? "alert" : undefined}
							className={cn(
								"min-w-0 flex-1 basis-48 text-sm",
								refusal ? "text-destructive" : "text-muted-foreground",
							)}
						>
							{refusal ||
								(sourceGone &&
									"The Source is gone: only shorter, by its keyframes.")}
						</p>
						<Button
							disabled={!whole || !labels.moved || sending}
							onClick={sourceGone ? () => setConfirming(true) : retrim}
						>
							Re-trim{whole && ` to ${formatLength(labels.length)}`}
						</Button>
					</>
				)}
			</div>
		</div>
	);
}

function StartStrip({
	path,
	start,
	end,
	oldStart,
	duration,
	selected,
	onPick,
}: {
	path: string;
	start: number | undefined;
	end: number | undefined;
	oldStart: number;
	duration: number;
	selected: boolean;
	onPick: (keyframe: number) => void;
}) {
	const [keyframes, setKeyframes] = useState<number[]>([]);
	useEffect(() => {
		if (start === undefined) return;
		const stop = new AbortController();
		framesAround(
			path,
			[[Math.max(0, start - STRIP_SPAN_SECONDS), start + STRIP_SPAN_SECONDS]],
			stop.signal,
		)
			.then((frames) =>
				setKeyframes(
					[...new Set(frames.keyframes)].sort((one, other) => one - other),
				),
			)
			.catch(() => {});
		return () => stop.abort();
	}, [path, start]);
	const nearest =
		start === undefined
			? -1
			: keyframes.reduce(
					(best, keyframe, index) =>
						Math.abs(keyframe - start) < Math.abs(keyframes[best] - start)
							? index
							: best,
					0,
				);
	const near =
		nearest < 0 ? [] : keyframes.slice(Math.max(0, nearest - 3), nearest + 4);
	const strip = useRef<HTMLDivElement>(null);
	const startShown = keyframes[nearest];
	useEffect(() => {
		const picked = strip.current?.querySelector<HTMLElement>(
			"[aria-pressed=true]",
		);
		if (strip.current && picked && startShown !== undefined)
			strip.current.scrollLeft =
				picked.offsetLeft -
				(strip.current.clientWidth - picked.offsetWidth) / 2;
	}, [startShown]);
	return (
		<section
			aria-label="Start"
			className={cn(
				"min-w-0 rounded-md p-2 ring-1",
				selected ? "ring-primary/60" : "ring-border",
			)}
		>
			<h2 className="pb-1 font-semibold">
				Starts on{" "}
				<span className="font-normal text-muted-foreground">
					a keyframe: pick one
				</span>{" "}
				<KeyHint>I</KeyHint>
			</h2>
			<div ref={strip} className="relative flex gap-1.5 overflow-x-auto p-0.5">
				{near.map((keyframe) => {
					const current = keyframes[nearest] === keyframe;
					return (
						<button
							key={keyframe}
							type="button"
							aria-pressed={current}
							disabled={end !== undefined && keyframe >= end}
							onClick={() => onPick(keyframe)}
							className={cn(
								"flex w-28 shrink-0 flex-col gap-1 rounded-md p-1 text-left tabular-nums outline-none ring-1 focus-visible:ring-3 focus-visible:ring-ring/50 disabled:opacity-30",
								current
									? "bg-primary/15 ring-2 ring-primary"
									: "ring-border hover:bg-accent/50",
							)}
						>
							<img
								src={thumbnailUrl(path, keyframe + 0.001)}
								alt=""
								className="aspect-video w-full rounded-sm bg-black object-contain"
							/>
							<span>{clock(keyframe, duration, true)}</span>
							<span className="text-muted-foreground">
								{distance(oldStart, keyframe)}
							</span>
						</button>
					);
				})}
			</div>
		</section>
	);
}
