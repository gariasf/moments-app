import { cn } from "cn";
import {
	Link2,
	ListMinus,
	ListOrdered,
	ListPlus,
	Maximize,
	Minimize,
	PictureInPicture,
	PictureInPicture2,
	Scissors,
	SkipBack,
	SkipForward,
	Volume2,
	VolumeX,
	X,
} from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { Button } from "@/components/ui/button";
import {
	beginPlay,
	deviceKind,
	type Play,
	reachEnd,
	report,
	seek,
	timeUpdate,
	type VideoClock,
	withOffset,
} from "./play";
import { ShareDialog } from "./ShareDialog";
import { type LibraryMoment, Toolbar, useShell } from "./Shell";
import { useTabTitle } from "./title";

type IPhoneVideo = HTMLVideoElement & {
	webkitEnterFullscreen?: () => void;
	webkitPresentationMode?: string;
	webkitSupportsPresentationMode?: (mode: string) => boolean;
	webkitSetPresentationMode?: (mode: string) => void;
	webkitCurrentPlaybackTargetIsWireless?: boolean;
};

// A Home Screen web app has pictureInPictureEnabled true where Picture in Picture fails (WebKit bug 303885).
// WebKit answers no until the element has loaded a file.
const offersPictureInPicture = (element: IPhoneVideo) =>
	element.webkitSupportsPresentationMode
		? element.webkitSupportsPresentationMode("picture-in-picture")
		: document.pictureInPictureEnabled === true;

const posterOf = (title: string) =>
	`/api/moments/${encodeURIComponent(title)}/poster`;

const LOCK_PAUSE_GRACE_MS = 1000;

const fileOf = (title: string) =>
	`/api/moments/${encodeURIComponent(title)}/file`;

type MomentElement = HTMLMediaElement &
	Pick<
		IPhoneVideo,
		"webkitPresentationMode" | "webkitCurrentPlaybackTargetIsWireless"
	>;

const clockOf = (element: MomentElement): VideoClock => ({
	timeSeconds: element.currentTime,
	durationSeconds: element.duration,
	visible: !document.hidden,
	muted: element.muted,
	pictureInPicture:
		document.pictureInPictureElement === element ||
		element.webkitPresentationMode === "picture-in-picture",
	airPlay: element.webkitCurrentPlaybackTargetIsWireless === true,
});

// Mount it inside flushSync from the tap that opens it: play() must run within that tap for sound.
export function MomentPlayer({
	moments,
	asQueue,
	onClose,
	onMove,
	onRetrim,
	queueToggle,
}: {
	moments: LibraryMoment[];
	asQueue: boolean;
	onClose: () => void;
	onMove: (title: string) => void;
	onRetrim: (title: string) => void;
	queueToggle?: { queued: boolean; onToggle: () => void };
}) {
	const player = useRef<HTMLDivElement>(null);
	const video = useRef<IPhoneVideo>(null);
	const sound = useRef<HTMLAudioElement>(null);
	const handedOff = useRef(false);
	const videoPausedAtMs = useRef(Number.NEGATIVE_INFINITY);
	const pausedByOwner = useRef(false);
	const elementHoldingMoment = () =>
		handedOff.current ? sound.current : video.current;
	const [index, setIndex] = useState(0);
	const [startedIndex, setStartedIndex] = useState<number>();
	const [muted, setMuted] = useState(false);
	const [fullScreen, setFullScreen] = useState(false);
	const [sharing, setSharing] = useState(false);
	const { sharingSetUp } = useShell();
	const [pictureInPicture, setPictureInPicture] = useState(false);
	const [pictureInPictureOffered, setPictureInPictureOffered] = useState(false);
	const [problem, setProblem] = useState<{ index: number; message: string }>();
	const { title, sourceName, identity } = moments[index];
	useTabTitle(title);
	const counted = useRef<Play>(undefined);
	const sendReport = () => {
		const { identity } = moments[index];
		const play = counted.current;
		if (
			!play ||
			!identity ||
			play.watchedSeconds + play.listenedSeconds + play.loops === 0
		)
			return;
		navigator.sendBeacon(
			"/api/plays",
			JSON.stringify(
				report(
					play,
					{ ...moments[index], identity },
					deviceKind(navigator.userAgent, navigator.maxTouchPoints),
				),
			),
		);
	};
	const count = () => {
		const element = elementHoldingMoment();
		if (!counted.current || !element) return;
		const clock = clockOf(element);
		counted.current = timeUpdate(counted.current, clock);
		if (!counted.current.ended) return;
		sendReport();
		counted.current = beginPlay(clock, withOffset(new Date()), asQueue);
	};
	const endPlay = () => {
		count();
		sendReport();
		counted.current = undefined;
	};
	const skip = (offset: number) => playAt(indexAfter(offset));
	const handOffSound = () => {
		const videoElement = video.current;
		const soundElement = sound.current;
		if (
			!videoElement ||
			!soundElement ||
			handedOff.current ||
			pausedByOwner.current
		)
			return;
		const clock = clockOf(videoElement);
		if (clock.muted || clock.pictureInPicture || clock.airPlay) return;
		count();
		soundElement.currentTime = videoElement.currentTime;
		handedOff.current = true;
		soundElement.play().catch(() => {
			handedOff.current = false;
			videoElement.muted = false;
			videoElement.play().catch(() => null);
		});
		videoElement.pause();
		// WebKit's Now Playing prefers an unmuted <video>, paused or not, to the <audio>.
		videoElement.muted = true;
	};
	const followVisibility = () => {
		const videoElement = video.current;
		const soundElement = sound.current;
		if (!videoElement || !soundElement) return;
		if (document.hidden) {
			// iOS may pause the video for the lock before the page hears it is hidden.
			if (
				videoElement.paused &&
				performance.now() - videoPausedAtMs.current < LOCK_PAUSE_GRACE_MS
			)
				handOffSound();
		} else if (handedOff.current) {
			count();
			handedOff.current = false;
			videoElement.muted = false;
			videoElement.currentTime = soundElement.currentTime;
			if (soundElement.paused) videoElement.pause();
			else videoElement.play().catch(() => null);
			soundElement.pause();
		}
	};
	const latest = useRef({
		count,
		sendReport,
		skip,
		followVisibility,
		elementHoldingMoment,
	});
	latest.current = {
		count,
		sendReport,
		skip,
		followVisibility,
		elementHoldingMoment,
	};

	useEffect(() => {
		const send = () => latest.current.sendReport();
		const onVisibilityChange = () => {
			latest.current.count();
			if (document.hidden) send();
			latest.current.followVisibility();
		};
		const minuteTimer = setInterval(() => {
			const element = latest.current.elementHoldingMoment();
			if (element && !element.paused) send();
		}, 60_000);
		document.addEventListener("visibilitychange", onVisibilityChange);
		addEventListener("pagehide", send);
		return () => {
			clearInterval(minuteTimer);
			document.removeEventListener("visibilitychange", onVisibilityChange);
			removeEventListener("pagehide", send);
			send();
		};
	}, []);

	useEffect(() => {
		const element = video.current;
		if (!element) return;
		const onPresentationChange = () => {
			latest.current.count();
			setPictureInPicture(clockOf(element).pictureInPicture);
			latest.current.followVisibility();
		};
		const events = [
			"enterpictureinpicture",
			"leavepictureinpicture",
			"webkitpresentationmodechanged",
		];
		for (const name of events)
			element.addEventListener(name, onPresentationChange);
		return () => {
			for (const name of events)
				element.removeEventListener(name, onPresentationChange);
		};
	}, []);

	useEffect(() => {
		if (!("mediaSession" in navigator)) return;
		const { mediaSession } = navigator;
		mediaSession.metadata = new MediaMetadata({
			title,
			artist: sourceName ?? "",
			artwork: [{ src: posterOf(title), type: "image/jpeg" }],
		});
		const tracks = [
			["previoustrack", -1],
			["nexttrack", 1],
		] as const;
		for (const [action, offset] of tracks)
			mediaSession.setActionHandler(
				action,
				asQueue ? () => latest.current.skip(offset) : null,
			);
		mediaSession.setActionHandler("play", () => {
			latest.current
				.elementHoldingMoment()
				?.play()
				.catch(() => null);
		});
		// A pause the owner asks for while hidden must not hand the sound on.
		mediaSession.setActionHandler("pause", () => {
			pausedByOwner.current = !handedOff.current;
			latest.current.elementHoldingMoment()?.pause();
		});
		// WebKit sends every remote command to the page once it has any handler.
		mediaSession.setActionHandler("seekto", ({ seekTime }) => {
			const element = latest.current.elementHoldingMoment();
			if (element && seekTime !== undefined) element.currentTime = seekTime;
		});
		return () => {
			mediaSession.metadata = null;
			for (const action of [
				"previoustrack",
				"nexttrack",
				"play",
				"pause",
				"seekto",
			] as const)
				mediaSession.setActionHandler(action, null);
		};
	}, [title, sourceName, asQueue]);

	useLayoutEffect(() => {
		sound.current?.load();
	}, []);

	useLayoutEffect(() => {
		if (handedOff.current) {
			sound.current?.play().catch(() => null);
			return;
		}
		const element = video.current;
		const refused = (error: Error) => {
			if (error.name !== "AbortError")
				setProblem({ index, message: error.message });
		};
		element?.play().catch((error: Error) => {
			if (error.name !== "NotAllowedError") return refused(error);
			element.muted = true;
			element.play().catch(refused);
		});
	}, [index]);

	useEffect(() => {
		const onFullScreenChange = () =>
			setFullScreen(document.fullscreenElement === player.current);
		const onKeyDown = (event: KeyboardEvent) => {
			if (event.key === "Escape" && !document.fullscreenElement && !sharing)
				onClose();
		};
		document.addEventListener("fullscreenchange", onFullScreenChange);
		document.addEventListener("keydown", onKeyDown);
		return () => {
			document.removeEventListener("fullscreenchange", onFullScreenChange);
			document.removeEventListener("keydown", onKeyDown);
		};
	}, [onClose, sharing]);

	function toggleFullScreen() {
		if (document.fullscreenElement) document.exitFullscreen();
		else if (document.fullscreenEnabled) player.current?.requestFullscreen();
		else video.current?.webkitEnterFullscreen?.();
	}

	function togglePictureInPicture() {
		const element = video.current;
		if (!element) return;
		if (element.webkitSetPresentationMode)
			element.webkitSetPresentationMode(
				pictureInPicture ? "inline" : "picture-in-picture",
			);
		else if (document.pictureInPictureElement) document.exitPictureInPicture();
		else element.requestPictureInPicture();
	}

	const indexAfter = (offset: number) =>
		(index + offset + moments.length) % moments.length;
	const moveTo = (position: number) => {
		if (position === index) return;
		endPlay();
		setIndex(position);
		onMove(moments[position].title);
	};
	const playAt = (position: number) => flushSync(() => moveTo(position));
	const onPlaying = (element: MomentElement) => {
		setStartedIndex(index);
		setProblem(undefined);
		counted.current ??= beginPlay(
			clockOf(element),
			withOffset(new Date()),
			asQueue,
		);
	};
	const onEnded = (element: MomentElement) => {
		if (counted.current)
			counted.current = reachEnd(counted.current, clockOf(element));
		moveTo(indexAfter(1));
	};

	return (
		<div
			ref={player}
			className="flex h-svh min-w-0 flex-1 flex-col bg-background"
		>
			<Toolbar>
				<div className="min-w-0 flex-1 leading-tight">
					<h1 title={title} className="truncate font-semibold">
						{title}
					</h1>
					{sourceName && (
						<p className="truncate text-muted-foreground text-xs">
							{sourceName}
						</p>
					)}
				</div>
				{asQueue && (
					<div className="flex items-center">
						<Button
							variant="ghost"
							size="icon"
							aria-label="Previous"
							onClick={() => playAt(indexAfter(-1))}
						>
							<SkipBack />
						</Button>
						<span className="px-1 font-medium text-sm tabular-nums">
							{index + 1} / {moments.length}
						</span>
						<Button
							variant="ghost"
							size="icon"
							aria-label="Next"
							onClick={() => playAt(indexAfter(1))}
						>
							<SkipForward />
						</Button>
					</div>
				)}
				{identity && (
					<Button
						variant="ghost"
						aria-label="Re-trim"
						className="max-sm:size-8 max-sm:px-0"
						onClick={() => onRetrim(title)}
					>
						<Scissors />
						<span className="max-sm:hidden">Re-trim</span>
					</Button>
				)}
				{sharingSetUp && (
					<Button
						variant="ghost"
						aria-label="Share"
						title={identity ? undefined : "Not saved by Moments"}
						disabled={!identity}
						className="max-sm:size-8 max-sm:px-0"
						onClick={() => setSharing(true)}
					>
						<Link2 />
						<span className="max-sm:hidden">Share</span>
					</Button>
				)}
				{queueToggle && (
					<Button
						variant="ghost"
						size="icon"
						aria-label={
							queueToggle.queued ? "Remove from Queue" : "Add to Queue"
						}
						onClick={queueToggle.onToggle}
					>
						{queueToggle.queued ? <ListMinus /> : <ListPlus />}
					</Button>
				)}
				<Button
					variant="ghost"
					size="icon"
					aria-label={muted ? "Unmute" : "Mute"}
					onClick={() => {
						if (video.current) video.current.muted = !video.current.muted;
					}}
				>
					{muted ? <VolumeX /> : <Volume2 />}
				</Button>
				{pictureInPictureOffered && (
					<Button
						variant="ghost"
						size="icon"
						aria-label={
							pictureInPicture
								? "Exit Picture in Picture"
								: "Picture in Picture"
						}
						onClick={togglePictureInPicture}
					>
						{pictureInPicture ? <PictureInPicture /> : <PictureInPicture2 />}
					</Button>
				)}
				<Button
					variant="ghost"
					size="icon"
					aria-label={fullScreen ? "Exit full screen" : "Full screen"}
					onClick={toggleFullScreen}
				>
					{fullScreen ? <Minimize /> : <Maximize />}
				</Button>
				<Button
					variant="ghost"
					aria-label="Close"
					aria-keyshortcuts="Escape"
					className="text-muted-foreground max-sm:size-8 max-sm:px-0"
					onClick={onClose}
				>
					<X />
					<span className="max-sm:hidden">Close</span>
					<kbd className="rounded bg-foreground/10 px-1 font-sans text-[10px] max-sm:hidden pointer-coarse:hidden">
						Esc
					</kbd>
				</Button>
			</Toolbar>
			<ShareDialog title={title} open={sharing} onOpenChange={setSharing} />
			<div className="flex min-h-0 flex-1 flex-col md:flex-row">
				<div className="relative min-h-0 min-w-0 flex-1 bg-black text-white">
					{/* biome-ignore lint/a11y/useMediaCaption: no subtitles in v1 (#17) */}
					<video
						ref={video}
						src={fileOf(title)}
						loop={moments.length === 1}
						playsInline
						preload="auto"
						onLoadedMetadata={(event) =>
							setPictureInPictureOffered(
								offersPictureInPicture(event.currentTarget),
							)
						}
						onPlaying={(event) => onPlaying(event.currentTarget)}
						onPlay={() => {
							pausedByOwner.current = false;
						}}
						onPause={(event) => {
							videoPausedAtMs.current = performance.now();
							const { paused, ended } = event.currentTarget;
							if (document.hidden && paused && !ended) handOffSound();
						}}
						onTimeUpdate={count}
						onSeeking={() => {
							if (counted.current) counted.current = seek(counted.current);
						}}
						onEnded={(event) => onEnded(event.currentTarget)}
						onVolumeChange={(event) => {
							count();
							setMuted(event.currentTarget.muted);
						}}
						onError={(event) =>
							setProblem({
								index,
								message:
									event.currentTarget.error?.message ||
									"the browser can't play its file",
							})
						}
						className="absolute inset-0 size-full object-contain"
					/>
					{/* biome-ignore lint/a11y/useMediaCaption: no subtitles in v1 (#17) */}
					<audio
						ref={sound}
						src={fileOf(title)}
						loop={moments.length === 1}
						preload="auto"
						onPlaying={(event) => onPlaying(event.currentTarget)}
						onTimeUpdate={count}
						onEnded={(event) => onEnded(event.currentTarget)}
					/>
					{problem?.index === index && (
						<p
							role="alert"
							className="absolute inset-0 grid place-items-center p-6 text-center text-sm"
						>
							Can't play this Moment: {problem.message}
						</p>
					)}
					<p
						key={index}
						data-title
						className={cn(
							"pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/70 px-6 pt-16 pb-8 font-heading text-xl",
							startedIndex === index &&
								"animate-out fade-out fill-mode-forwards delay-2500 duration-1000",
						)}
					>
						{title}
					</p>
				</div>
				{asQueue && (
					<section
						aria-labelledby="playing-queue-heading"
						className="max-h-2/5 shrink-0 overflow-y-auto border-t p-3 md:max-h-none md:w-72 md:border-t-0 md:border-l"
					>
						<h2
							id="playing-queue-heading"
							className="flex items-center gap-2 px-1 pb-2 font-semibold text-muted-foreground text-xs uppercase tracking-wider"
						>
							<ListOrdered className="size-3.5" /> Queue · loops
						</h2>
						<ol className="flex flex-col gap-1">
							{moments.map((moment, position) => (
								<li key={moment.title}>
									<button
										type="button"
										aria-current={position === index ? "true" : undefined}
										onClick={() => playAt(position)}
										className={cn(
											"flex w-full items-center gap-2 rounded-md p-1.5 text-left outline-none focus-visible:ring-3 focus-visible:ring-ring/50",
											position === index
												? "bg-primary/15 ring-1 ring-primary/50"
												: "hover:bg-accent/50",
										)}
									>
										<span className="w-4 shrink-0 text-muted-foreground text-xs tabular-nums">
											{position + 1}
										</span>
										<span className="aspect-video w-16 shrink-0 overflow-hidden rounded-sm bg-black">
											<img
												src={posterOf(moment.title)}
												alt=""
												onError={(event) => {
													event.currentTarget.hidden = true;
												}}
												className="size-full object-contain"
											/>
										</span>
										<span className="min-w-0 flex-1">
											<span
												title={moment.title}
												className="block truncate font-semibold text-xs"
											>
												{moment.title}
											</span>
											{moment.sourceName && (
												<span className="block truncate text-muted-foreground text-xs">
													{moment.sourceName}
												</span>
											)}
										</span>
									</button>
								</li>
							))}
						</ol>
					</section>
				)}
			</div>
		</div>
	);
}
