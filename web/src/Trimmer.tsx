import { cn } from "cn";
import {
	ChevronLeft,
	ChevronRight,
	ChevronsLeft,
	ChevronsRight,
	Pause,
	Play,
	X,
} from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import {
	AlertDialog,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import {
	deleteSource,
	dismissSave,
	framesAround,
	listMoments,
	listMounts,
	listSaves,
	type Mount,
	makeSave,
	retrySave,
	type Video,
} from "./api";
import { clock, formatLength, plural } from "./format";
import { KeyHint } from "./KeyHint";
import { useMarks, useSourcePlayback } from "./markedSource";
import {
	around,
	beforeEnd,
	clear,
	FAR_SECONDS,
	isModified,
	lastFrame,
	type Marks,
	type Nudge,
	noMarks,
	prefill,
	press,
	seek,
	setAt,
	span,
	typed,
	typedSpan,
} from "./marks";
import { type AudioTrack, type Playback, type Probe, toggle } from "./player";
import { SeekBar } from "./SeekBar";
import { type Place, SourceBrowser } from "./SourceBrowser";
import {
	afterPoll,
	anyOnItsWay,
	type MomentFromHere,
	madeFromSource,
	type Save,
	saveStatus,
	taken,
} from "./saves";
import { useLeaveGuard, useShell } from "./shellContext";
import { Toolbar } from "./Toolbar";
import { useTabTitle } from "./title";
import { formatSize } from "./upload";

const answered = (save: Save): Save => ({
	...save,
	answered: performance.now(),
});

export function Trimmer({ place }: { place: Place }) {
	const [source, setSource] = useState<Video>();
	const [asking, setAsking] = useState(false);
	const [afterLeaving, setAfterLeaving] = useState<() => void>();
	const leave = () => {
		setAsking(false);
		setSource(undefined);
		setAfterLeaving(undefined);
		afterLeaving?.();
	};
	const askFirst = (afterAnswer: () => void) => {
		setAfterLeaving(() => afterAnswer);
		setAsking(true);
	};
	const open = (video: Video) => {
		if (video.path === source?.path) return;
		if (source?.deletable) askFirst(() => setSource(video));
		else setSource(video);
	};
	const done = source?.deletable ? () => setAsking(true) : leave;
	const [placeShown, setPlaceShown] = useState(place);
	if (place !== placeShown) {
		setPlaceShown(place);
		if (source && matchMedia("(width < 48rem)").matches) done();
	}
	useLeaveGuard(source?.deletable ? askFirst : undefined);
	useTabTitle(source?.sourceName ?? "Trimmer");
	return (
		<div className="grid flex-1 content-start md:content-stretch md:grid-cols-[20rem_minmax(0,1fr)] md:grid-rows-[auto_1fr]">
			<Toolbar>
				<h1 className="min-w-0 truncate font-heading text-lg">
					{source?.sourceName ?? "Trimmer"}
				</h1>
				{source && (
					<>
						<span className="shrink-0 text-muted-foreground text-sm tabular-nums">
							{formatSize(source.size)}
						</span>
						<Button variant="ghost" className="ml-auto" onClick={done}>
							Done
						</Button>
					</>
				)}
			</Toolbar>
			<div
				className={cn(
					"md:sticky md:top-0 md:col-start-1 md:row-span-2 md:row-start-1 md:h-svh md:self-start md:border-r",
					source && "hidden md:block",
				)}
			>
				<SourceBrowser place={place} playing={source?.path} onOpen={open} />
			</div>
			{source ? (
				<main className="mx-auto w-full max-w-5xl p-4 pb-6 md:col-start-2 md:p-5">
					<Player
						key={source.path}
						{...source}
						asking={asking}
						onStay={() => {
							setAsking(false);
							setAfterLeaving(undefined);
						}}
						onLeave={leave}
					/>
				</main>
			) : (
				<NoSource />
			)}
		</div>
	);
}

function NoSource() {
	const [mounts, setMounts] = useState<Mount[]>([]);
	useEffect(() => {
		listMounts()
			.then(setMounts)
			.catch(() => {});
	}, []);
	return (
		<main className="grid place-items-center p-6 text-center md:col-start-2">
			<div className="flex max-w-sm flex-col gap-3">
				<p className="hidden text-muted-foreground text-sm md:block">
					Pick a Source on the left, or drop a video there.
				</p>
				<p className="text-muted-foreground text-xs">
					{mounts.map((mount) => (
						<span
							key={mount.path}
							className={
								mount.access === mount.want ? undefined : "text-destructive"
							}
						>
							{mount.path || "Home"} is {mount.access}
							{mount.access !== mount.want && `, and should be ${mount.want}`}.{" "}
						</span>
					))}
				</p>
			</div>
		</main>
	);
}

function Player({
	path,
	sourceName,
	name,
	size,
	asking,
	onStay,
	onLeave,
}: Video & { asking: boolean; onStay: () => void; onLeave: () => void }) {
	const { setLibrary } = useShell();
	const [rate, setRate] = useState(1);
	const [tracks, setTracks] = useState<AudioTrack[]>([]);
	const [track, setTrack] = useState(0);
	const showTracks = useCallback(({ audioTracks = [] }: Probe) => {
		setTracks(audioTracks);
		setTrack(audioTracks.findIndex((audioTrack) => audioTrack.default));
	}, []);
	const { video, videoProps, playback, problem, time, duration, paused } =
		useSourcePlayback(path, showTracks);
	const { marks, latest, change, later, waiting, nudgeNow } = useMarks(
		path,
		playback,
		noMarks,
	);
	const [title, setTitle] = useState<string>();
	const [saves, setSaves] = useState<Save[]>([]);
	const [moments, setMoments] = useState<MomentFromHere[]>([]);
	const savesNow = useRef(saves);
	savesNow.current = saves;
	const lastFrames = useRef(new Map<number, number>());
	const refused = useRef(0);
	// Not cleared on close, so a Save already asked for still goes out.
	const saveMarks = useRef<() => void>(undefined);
	const saveInTurn = useCallback(
		() => later(async () => saveMarks.current?.()),
		[later],
	);
	const put = (save: Save, replacing?: number) =>
		setSaves((all) =>
			replacing === undefined
				? [...all, save]
				: all.map((other) => (other.id === replacing ? save : other)),
		);
	const send = (sent: string, replacing?: number) =>
		makeSave(sent).then(
			(made) => put(answered(made), replacing),
			(error: Error) =>
				put(
					{
						...JSON.parse(sent),
						id: -++refused.current,
						state: "failed",
						error: error.message,
						sent,
					},
					replacing,
				),
		);
	const listedAgain = ({ status }: Error & { status?: number }) => {
		if (status !== 404 && status !== 409) return false;
		refresh.current?.(new AbortController().signal);
		return true;
	};
	const retry = (save: Save) => {
		if (save.sent) {
			send(save.sent, save.id);
			return;
		}
		retrySave(save.id).then(
			(made) => put(answered(made), save.id),
			(error: Error) => {
				if (!listedAgain(error))
					put({ ...save, error: error.message }, save.id);
			},
		);
	};
	const dismiss = async (save: Save) => {
		try {
			if (!save.sent) await dismissSave(save.id);
		} catch (error) {
			if (!listedAgain(error as Error))
				put(
					{ ...save, error: `Dismiss failed: ${(error as Error).message}` },
					save.id,
				);
			return;
		}
		setSaves((all) => all.filter((other) => other.id !== save.id));
	};
	const made = madeFromSource(moments, saves);
	const loadMoments = async (signal: AbortSignal) => {
		const library = await listMoments(signal);
		setLibrary(library);
		const fromHere = library
			.filter((moment) => moment.sourcePath === path)
			.reverse();
		return Promise.all(
			fromHere.map(async (moment) => {
				const end = moment.end || moment.start + moment.length;
				const before = beforeEnd(end);
				if (!lastFrames.current.has(end)) {
					const frames = await framesAround(
						path,
						[[before, before]],
						signal,
					).catch(() => undefined);
					const last = frames && lastFrame(frames, end);
					if (last !== undefined) lastFrames.current.set(end, last);
				}
				return { ...moment, end, last: lastFrames.current.get(end) };
			}),
		);
	};
	const newestApplied = useRef(0);
	const refresh =
		useRef<(signal: AbortSignal, withMoments?: boolean) => void>(undefined);
	refresh.current = async (signal, withMoments) => {
		const askedAtMs = performance.now();
		const listed = await listSaves(signal).catch(() => undefined);
		if (!listed) return;
		const ours = listed.filter((save) => save.path === path);
		let fromHere: MomentFromHere[] | undefined;
		if (withMoments || afterPoll(savesNow.current, ours, askedAtMs).finished) {
			fromHere = await loadMoments(signal).catch(() => undefined);
			if (!fromHere) return;
		}
		if (fromHere) setMoments(fromHere);
		if (askedAtMs < newestApplied.current) return;
		newestApplied.current = askedAtMs;
		setSaves((all) => afterPoll(all, ours, askedAtMs).saves);
	};
	useEffect(() => {
		saveMarks.current = () => {
			const { start, end } = latest.current;
			if (
				start === undefined ||
				end === undefined ||
				taken(made, latest.current)
			)
				return;
			const named = title?.trim() || prefill(sourceName, start);
			change(() => noMarks);
			setTitle(undefined);
			playback.current?.loop();
			playback.current?.seek(end + 0.001);
			video.current?.play().catch(() => {});
			const audio = track < 0 ? undefined : track;
			send(JSON.stringify({ path, start, end, audio, title: named }));
		};
	});
	useEffect(() => {
		const stop = new AbortController();
		refresh.current?.(stop.signal, true);
		return () => stop.abort();
	}, []);
	useEffect(() => {
		if (!asking) return;
		const stop = new AbortController();
		refresh.current?.(stop.signal, true);
		return () => stop.abort();
	}, [asking]);
	const onItsWay = anyOnItsWay(saves);
	useEffect(() => {
		if (!onItsWay) return;
		const stop = new AbortController();
		const poll = () => refresh.current?.(stop.signal);
		poll();
		const every = setInterval(poll, 1000);
		return () => {
			clearInterval(every);
			stop.abort();
		};
	}, [onItsWay]);
	useEffect(() => {
		if (video.current) video.current.playbackRate = rate;
	}, [rate, video]);
	useEffect(() => {
		const moved = (player: Playback) =>
			change((current) => seek(current, player.playhead()));
		const move = (asked: Nudge) =>
			later(async (signal) => {
				const [element, player] = [video.current, playback.current];
				if (span(latest.current, asked)) await nudgeNow(asked, signal);
				else if (!asked.edge && !asked.far && element && player) {
					if (element.paused) player.step(asked.by);
					else player.jump(5 * asked.by);
					moved(player);
				}
			});
		const onKey = (event: KeyboardEvent) => {
			const [element, player] = [video.current, playback.current];
			const key = event.key.toLowerCase();
			if (
				!element ||
				!player ||
				isModified(event) ||
				!element.checkVisibility()
			)
				return;
			if (
				event.target instanceof Element &&
				event.target.closest("[role=listbox],[role=alertdialog]")
			)
				return;
			if (event.target instanceof HTMLInputElement) {
				if (key === "escape") event.target.blur();
				return;
			}
			const marked = latest.current;
			if (key === "tab" && marked.start === undefined && !waiting()) return;
			const whole = marked.start !== undefined && marked.end !== undefined;
			if (key === "enter" && !whole && !waiting()) return;
			switch (key) {
				case " ":
					if (!event.repeat) toggle(element);
					break;
				case "j":
					player.jump(-10);
					moved(player);
					break;
				case "l":
					player.jump(10);
					moved(player);
					break;
				case "arrowleft":
				case "arrowright":
					if (!event.repeat || !waiting())
						move({ by: key === "arrowleft" ? -1 : 1, far: event.shiftKey });
					break;
				case "enter":
					if (!event.repeat) saveInTurn();
					break;
				case "i":
				case "o":
				case "\\":
				case "escape":
				case "tab": {
					if (event.repeat) break;
					const at = player.playhead();
					later(async (signal) => {
						const spans = around(key, at);
						const frames = await framesAround(path, spans, signal);
						change((current) => press(current, key, at, frames));
					});
					break;
				}
				default:
					return;
			}
			event.preventDefault(); // or Space scrolls the page and clicks a focused button
			event.stopPropagation(); // or a focused picker picks by first letter
		};
		// Before the page's own handlers, so the keys are the Trimmer's wherever
		// the focus is, but in a list or the title.
		addEventListener("keydown", onKey, true);
		return () => removeEventListener("keydown", onKey, true);
	}, [
		path,
		change,
		later,
		waiting,
		nudgeNow,
		latest,
		video,
		playback,
		saveInTurn,
	]);
	const edits: EdgeEdits = {
		clear: (edge) => later(async () => change((marks) => clear(marks, edge))),
		reset: () => later(async () => change(() => noMarks)),
		type: (edge, text) =>
			new Promise((resolve) =>
				later(async (signal) => {
					const duration = video.current?.duration || Infinity;
					const time = typed(latest.current, edge, text, duration);
					if (typeof time === "string") return resolve(time);
					const frames = await framesAround(
						path,
						[typedSpan(time)],
						signal,
					).catch(() => undefined);
					if (!frames) return resolve("The frames there didn't load");
					const placed = setAt(latest.current, edge, time, frames);
					if (typeof placed === "string") return resolve(placed);
					change(() => placed);
					resolve("");
				}),
			),
	};
	const playOrPause = paused ? "Play" : "Pause";
	const markedLength =
		marks.start === undefined || marks.end === undefined
			? undefined
			: marks.end - marks.start;
	return (
		<div>
			{/* 6rem is the Toolbar's h-14 plus main's md:p-5, top and bottom. */}
			<div className="flex flex-col gap-2 md:max-h-[calc(100svh-6rem)]">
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
					className="aspect-video min-h-0 w-full rounded-lg bg-black"
				/>
				<div
					hidden={!!problem}
					className="flex flex-col gap-3 rounded-lg border bg-black/30 p-3"
				>
					<div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs tabular-nums">
						<Button
							variant="secondary"
							size="sm"
							aria-label={playOrPause}
							aria-keyshortcuts="Space"
							title={`${playOrPause} (Space, or a click on the video)`}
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
						<span className="ml-auto flex items-center gap-1">
							{tracks.length > 1 && (
								<AudioPicker
									tracks={tracks}
									track={track}
									onPick={(trackIndex) => {
										setTrack(trackIndex);
										playback.current?.switchAudio(trackIndex);
									}}
								/>
							)}
							{[1, 1.5, 2].map((speed) => (
								<Button
									key={speed}
									size="xs"
									variant={speed === rate ? "secondary" : "ghost"}
									aria-pressed={speed === rate}
									onClick={() => setRate(speed)}
								>
									{speed}×
								</Button>
							))}
						</span>
					</div>
					<SeekBar
						path={path}
						time={time}
						duration={duration}
						marks={marks}
						made={made}
						onSeek={(to) => {
							playback.current?.seek(to);
							change((current) => seek(current, to));
						}}
					/>
					<Edges
						marks={marks}
						duration={duration}
						onNudge={(nudge) => later((signal) => nudgeNow(nudge, signal))}
						onClear={edits.clear}
						onReset={edits.reset}
						onType={edits.type}
					/>
				</div>
				<p role="status" hidden={!!problem} className="min-h-5 text-sm">
					{marks.note && `Start: ${marks.note}`}
				</p>
				<form
					hidden={!!problem}
					onSubmit={(event) => {
						event.preventDefault();
						if (document.activeElement instanceof HTMLElement)
							document.activeElement.blur();
						saveInTurn();
					}}
					className="flex gap-2"
				>
					<Input
						aria-label="Title"
						placeholder="Title"
						value={
							title ??
							(marks.start === undefined
								? ""
								: prefill(sourceName, marks.start))
						}
						onChange={(event) => setTitle(event.target.value)}
					/>
					<Button
						type="submit"
						aria-keyshortcuts="Enter"
						title="Save the marked Moment under its title (Enter); playback carries on from its end"
						disabled={markedLength === undefined || taken(made, marks)}
					>
						Save{markedLength !== undefined && ` ${formatLength(markedLength)}`}
						<KeyHint className="bg-primary-foreground/15 text-primary-foreground">
							↵
						</KeyHint>
					</Button>
				</form>
			</div>
			{/* In the page from the start: a live region added later isn't announced. */}
			<table
				hidden={!!problem}
				aria-label="Made from this Source"
				aria-live="polite"
				className={cn("w-full text-sm", made.length > 0 && "mt-4")}
			>
				{made.length > 0 && (
					<caption className="pb-1 text-left font-semibold text-muted-foreground text-xs uppercase tracking-wider">
						Made from this Source
					</caption>
				)}
				<tbody className="divide-y">
					{made.map(({ key, title, start, marks: madeFrom, save, length }) => (
						<tr key={key}>
							<td className="py-1">
								<Button
									variant="ghost"
									size="xs"
									className="-ml-2 h-auto min-h-6 whitespace-normal text-left font-semibold"
									disabled={!madeFrom}
									title="Mark it again, to loop it"
									onClick={() =>
										madeFrom &&
										change(() => ({
											...madeFrom,
											edge: "end",
											loop: true,
											note: "",
										}))
									}
								>
									{title}
								</Button>
							</td>
							<td className="whitespace-nowrap py-1 pl-4 text-muted-foreground tabular-nums">
								at {formatLength(start)}
							</td>
							<td className="py-1 pl-4 text-right text-muted-foreground tabular-nums">
								{save ? saveStatus(save) : formatLength(length ?? 0)}
								{save?.state === "failed" && (
									<span className="ml-2 inline-flex gap-1">
										<Button
											variant="outline"
											size="xs"
											onClick={() => retry(save)}
										>
											Retry
										</Button>
										<Button
											variant="ghost"
											size="xs"
											onClick={() => dismiss(save)}
										>
											Dismiss
										</Button>
									</span>
								)}
							</td>
						</tr>
					))}
				</tbody>
			</table>
			<DoneSheet
				path={path}
				name={name}
				size={size}
				moments={moments.length}
				saves={saves}
				open={asking}
				onStay={onStay}
				onLeave={onLeave}
			/>
		</div>
	);
}

function DoneSheet({
	path,
	name,
	size,
	moments,
	saves,
	open,
	onStay,
	onLeave,
}: {
	path: string;
	name: string;
	size: number;
	moments: number;
	saves: Save[];
	open: boolean;
	onStay: () => void;
	onLeave: () => void;
}) {
	const [deleting, setDeleting] = useState(false);
	const [problem, setProblem] = useState("");
	const waitingFor = saves.some((save) => save.state === "failed")
		? "Retry or dismiss the failed Save from this Source first: a retry needs it."
		: saves.length
			? "Delete waits until the Saves from this Source are saved."
			: "";
	const deleteAndLeave = async () => {
		setDeleting(true);
		setProblem("");
		try {
			await deleteSource(path);
			onLeave();
		} catch (error) {
			setProblem((error as Error).message);
		} finally {
			setDeleting(false);
		}
	};
	return (
		<AlertDialog open={open} onOpenChange={(isOpen) => !isOpen && onStay()}>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle>Done with this Source?</AlertDialogTitle>
					<AlertDialogDescription>
						{moments
							? `${plural(moments, "Moment")} came from it. They keep playing after the Source is gone.`
							: "No Moments came from it."}
					</AlertDialogDescription>
				</AlertDialogHeader>
				<p className="text-sm">
					<span className="break-all font-medium">{name}</span>
					<span className="text-muted-foreground"> · {formatSize(size)}</span>
				</p>
				{waitingFor && (
					<p role="status" className="text-muted-foreground text-sm">
						{waitingFor}
					</p>
				)}
				{problem && (
					<p role="alert" className="text-destructive text-sm">
						{problem}
					</p>
				)}
				<AlertDialogFooter>
					<Button variant="outline" onClick={onLeave}>
						Keep it
					</Button>
					<Button
						variant="destructive"
						disabled={!!waitingFor || deleting}
						onClick={deleteAndLeave}
					>
						Delete the Source
					</Button>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	);
}

type EdgeEdits = {
	clear: (edge: Marks["edge"]) => void;
	reset: () => void;
	type: (edge: Marks["edge"], text: string) => Promise<string>;
};

function Edges({
	marks,
	duration,
	onNudge,
	onClear,
	onReset,
	onType,
}: {
	marks: Marks;
	duration: number;
	onNudge: (nudge: Nudge) => void;
	onClear: EdgeEdits["clear"];
	onReset: EdgeEdits["reset"];
	onType: EdgeEdits["type"];
}) {
	return (
		<div className="grid items-start gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
			{(["start", "end"] as const).map((edge) => {
				const name = edge === "start" ? "Start" : "End";
				const markKey = edge === "start" ? "I" : "O";
				const step = edge === "start" ? "a keyframe" : "a frame it can end on";
				const about = `about ${FAR_SECONDS[edge]} s`;
				const edgeTime = marks[edge];
				const selected = edgeTime !== undefined && marks.edge === edge;
				return (
					<div
						key={edge}
						title={`${markKey} marks the ${edge} at the playhead. Once both are marked, they loop until you seek away; \\ turns the loop off and on. Tab selects the other edge, and Esc clears the marks.`}
						className={cn(
							"flex flex-wrap items-center gap-1 rounded-md py-1 pr-1 pl-2.5 text-xs ring-1",
							selected ? "bg-primary/10 ring-primary/60" : "ring-border",
						)}
					>
						<span className="font-semibold">{name}</span>
						<KeyHint>{markKey}</KeyHint>
						<EdgeTime
							name={name}
							shown={
								edgeTime === undefined ? "" : clock(edgeTime, duration, true)
							}
							onType={(text) => onType(edge, text)}
						/>
						<Button
							size="icon-sm"
							variant="ghost"
							disabled={edgeTime === undefined}
							aria-label={`Clear the ${edge}`}
							title={`Clear the ${edge}, and keep the ${edge === "start" ? "end" : "start"}`}
							onClick={() => onClear(edge)}
						>
							<X />
						</Button>
						{(
							[
								[-1, true, ChevronsLeft, `${about} earlier`, "⇧←"],
								[-1, false, ChevronLeft, `${step} earlier`, "←"],
								[1, false, ChevronRight, `${step} later`, "→"],
								[1, true, ChevronsRight, `${about} later`, "⇧→"],
							] as const
						).map(([by, far, Icon, label, key]) => (
							<Button
								key={key}
								size="icon-sm"
								variant="ghost"
								disabled={marks[edge] === undefined}
								aria-label={`${name} ${label}`}
								title={`${name} ${label} (${key})`}
								onClick={() => onNudge({ edge, by, far })}
							>
								<Icon />
							</Button>
						))}
					</div>
				);
			})}
			<Button
				variant="ghost"
				size="xs"
				className="justify-self-end sm:col-span-2"
				disabled={marks.start === undefined && marks.end === undefined}
				aria-keyshortcuts="Escape"
				title="Clear both edges (Esc)"
				onClick={onReset}
			>
				Reset
				<KeyHint>Esc</KeyHint>
			</Button>
		</div>
	);
}

function EdgeTime({
	name,
	shown,
	onType,
}: {
	name: string;
	shown: string;
	onType: (text: string) => Promise<string>;
}) {
	const [text, setText] = useState<string>();
	const [refusal, setRefusal] = useState("");
	const refusalId = useId();
	if (text === undefined)
		return (
			<Button
				variant="ghost"
				size="xs"
				className="mr-1 ml-auto font-semibold text-sm tabular-nums"
				aria-label={`${name} at ${shown || "none"}; type a time`}
				title="Type a time, as 1:02:03.45, 2:03 or 123.4"
				onClick={() => {
					setRefusal("");
					setText(shown);
				}}
			>
				{shown || "–"}
			</Button>
		);
	return (
		<>
			<Input
				autoFocus
				aria-label={`${name} time`}
				aria-invalid={!!refusal}
				aria-describedby={refusal ? refusalId : undefined}
				className="mr-1 ml-auto h-7 w-24 px-2 text-sm tabular-nums md:text-sm"
				value={text}
				onFocus={(event) => event.currentTarget.select()}
				onChange={(event) => {
					setText(event.target.value);
					setRefusal("");
				}}
				onBlur={() => setText(undefined)}
				onKeyDown={async (event) => {
					if (event.key !== "Enter") return;
					event.preventDefault();
					const why = await onType(text);
					if (why) setRefusal(why);
					else setText(undefined);
				}}
			/>
			{refusal && (
				<p
					id={refusalId}
					role="alert"
					className="order-last basis-full pb-0.5 text-right text-destructive"
				>
					{refusal}
				</p>
			)}
		</>
	);
}

function AudioPicker({
	tracks,
	track,
	onPick,
}: {
	tracks: AudioTrack[];
	track: number;
	onPick: (track: number) => void;
}) {
	const items = tracks.map((audioTrack, index) => ({
		label: trackName(audioTrack),
		value: index,
	}));
	return (
		<Select
			items={items}
			value={track}
			onValueChange={(picked) =>
				picked !== null && picked !== track && onPick(picked)
			}
		>
			<SelectTrigger size="sm" aria-label="Audio track">
				<SelectValue />
			</SelectTrigger>
			<SelectContent>
				{items.map(({ label, value }) => (
					<SelectItem key={value} value={value}>
						{label}
					</SelectItem>
				))}
			</SelectContent>
		</Select>
	);
}

const languages = new Intl.DisplayNames("en", { type: "language" });

function trackName({ language, codec, channels }: AudioTrack) {
	const layout =
		{ 1: "mono", 2: "stereo", 6: "5.1", 7: "6.1", 8: "7.1" }[channels] ??
		`${channels} channels`;
	let name = "";
	try {
		if (language && language !== "und") name = languages.of(language) ?? "";
	} catch {
		name = language ?? "";
	}
	return [name, `${codec} ${layout}`].filter(Boolean).join(" · ");
}
