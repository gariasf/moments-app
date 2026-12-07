import {
	type ComponentProps,
	type RefObject,
	useCallback,
	useEffect,
	useRef,
	useState,
} from "react";
import { framesAround } from "./api";
import { type Marks, type Nudge, nudge, span } from "./marks";
import { type Playback, type Probe, playSource, toggle } from "./player";

export function useSourcePlayback(
	path: string,
	onOpen?: (probe: Probe) => void,
) {
	const video = useRef<HTMLVideoElement>(null);
	const playback = useRef<Playback>(null);
	const [problem, setProblem] = useState("");
	const [time, setTime] = useState(0);
	const [duration, setDuration] = useState(0);
	const [paused, setPaused] = useState(true);
	useEffect(() => {
		if (!video.current) return;
		playback.current = playSource(
			video.current,
			path,
			setProblem,
			undefined,
			onOpen,
		);
		return playback.current.stop;
	}, [path, onOpen]);
	const videoProps: ComponentProps<"video"> = {
		ref: video,
		hidden: !!problem,
		playsInline: true,
		onClick: () => toggle(video.current),
		onPlay: () => setPaused(false),
		onPause: () => setPaused(true),
		onTimeUpdate: (event) => setTime(event.currentTarget.currentTime),
		onDurationChange: (event) => setDuration(event.currentTarget.duration || 0),
	};
	return { video, videoProps, playback, problem, time, duration, paused };
}

type Mark = (signal: AbortSignal) => Promise<void>;

export function useMarks(
	path: string,
	playback: RefObject<Playback | null>,
	opened: Marks,
	onChange?: () => void,
) {
	const [marks, setMarks] = useState(opened);
	const latest = useRef(opened);
	const change = useCallback(
		(edit: (marks: Marks) => Marks) => {
			latest.current = edit(latest.current);
			setMarks(latest.current);
			onChange?.();
		},
		[onChange],
	);
	useEffect(() => {
		if (marks.loop) playback.current?.loop(marks.start, marks.end);
		else playback.current?.loop();
	}, [marks, playback]);
	const queue = useRef<{ later: (mark: Mark) => void; waiting: () => boolean }>(
		undefined,
	);
	useEffect(() => {
		const stop = new AbortController();
		let marking = Promise.resolve();
		let queued = 0;
		queue.current = {
			later: (mark) => {
				queued++;
				marking = marking
					.then(() => mark(stop.signal))
					.catch(() => {})
					.finally(() => queued--);
			},
			waiting: () => queued > 0,
		};
		return () => {
			stop.abort();
			queue.current = undefined;
		};
	}, []);
	const later = useCallback((mark: Mark) => queue.current?.later(mark), []);
	const waiting = useCallback(() => !!queue.current?.waiting(), []);
	const nudgeNow = useCallback(
		async (asked: Nudge, signal: AbortSignal) => {
			const over = span(latest.current, asked);
			if (!over) return;
			const frames = await framesAround(path, [over], signal);
			const { marks: next, preview } = nudge(latest.current, asked, frames);
			change(() => next);
			if (preview)
				playback.current?.hold(
					preview.hold,
					preview.play,
					next.start,
					next.end,
				);
		},
		[path, change, playback],
	);
	return { marks, latest, change, later, waiting, nudgeNow };
}
