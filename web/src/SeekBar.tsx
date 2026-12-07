import { cn } from "cn";
import { useEffect, useRef, useState } from "react";
import { thumbnailUrl } from "./api";
import { clock } from "./format";
import type { Marks } from "./marks";
import type { Stretch } from "./retrimLabels";
import type { Save } from "./saves";

type Made = { key: string; start: number; end: number; save?: Save };

// Half the server's 320-pixel thumbnail, for screens with two pixels to each.
const TIP_WIDTH = 160;

export function SeekBar({
	path,
	time,
	duration,
	marks,
	made,
	was,
	onSeek,
}: {
	path: string;
	time: number;
	duration: number;
	marks: Marks;
	made: Made[];
	was?: Stretch;
	onSeek: (time: number) => void;
}) {
	const [hover, setHover] = useState<{ time: number; left: number }>();
	const thumbnail = useLatestImage(hover && thumbnailUrl(path, hover.time));
	const along = (seconds: number) =>
		`${duration ? (seconds / duration) * 100 : 0}%`;
	return (
		<div
			role="slider"
			tabIndex={-1}
			aria-label="Seek"
			aria-valuemin={0}
			aria-valuemax={duration}
			aria-valuenow={time}
			aria-valuetext={clock(time, duration)}
			title="J and L jump 10 s; ← and → step a frame while paused, and 5 s while playing, until an edge is marked, which they then move"
			onPointerDown={(event) => {
				const bar = event.currentTarget.getBoundingClientRect();
				onSeek(((event.clientX - bar.left) / bar.width) * duration);
			}}
			onPointerMove={(event) => {
				if (!duration) return;
				const bar = event.currentTarget.getBoundingClientRect();
				// Whole pixels, so a spot hovered again is a cached thumbnail.
				const x = Math.round(event.clientX - bar.left);
				setHover({
					time: (Math.min(Math.max(x, 0), bar.width) / bar.width) * duration,
					left: Math.min(Math.max(x, TIP_WIDTH / 2), bar.width - TIP_WIDTH / 2),
				});
			}}
			onPointerLeave={() => setHover(undefined)}
			className="relative h-10 cursor-pointer rounded-md bg-foreground/5 text-xs tabular-nums"
		>
			{made.map(({ key, start, end, save }) => (
				<div
					key={key}
					aria-hidden
					className={cn(
						"absolute bottom-0 h-1 rounded-full",
						save?.state === "failed"
							? "bg-destructive/70"
							: save
								? "bg-emerald-400/30"
								: "bg-emerald-400/70",
					)}
					style={{ left: along(start), width: along(end - start) }}
				/>
			))}
			{was && (
				<div
					aria-hidden
					className="absolute inset-y-1 rounded-sm border border-foreground/50 border-dashed"
					style={{ left: along(was.start), width: along(was.end - was.start) }}
				/>
			)}
			{marks.start !== undefined && marks.end !== undefined && (
				<div
					aria-hidden
					className="absolute inset-y-0 bg-primary/30"
					style={{
						left: along(marks.start),
						width: along(marks.end - marks.start),
					}}
				/>
			)}
			{(["start", "end"] as const).map((edge) => {
				const at = marks[edge];
				return (
					at !== undefined && (
						<div
							key={edge}
							aria-hidden
							className="absolute inset-y-0 w-[3px] -translate-x-1/2 bg-primary"
							style={{ left: along(at) }}
						/>
					)
				);
			})}
			<div
				aria-hidden
				className="absolute inset-y-0 w-0.5 -translate-x-1/2 bg-white shadow-[0_0_6px_white]"
				style={{ left: along(time) }}
			/>
			{hover && (
				<div
					aria-hidden
					className="pointer-events-none absolute bottom-full z-10 mb-2 -translate-x-1/2 overflow-hidden rounded-md border bg-black text-center text-white"
					style={{ left: hover.left, width: TIP_WIDTH }}
				>
					{thumbnail ? (
						<img
							src={thumbnail}
							alt=""
							className="aspect-video w-full object-contain"
						/>
					) : (
						<div className="aspect-video" />
					)}
					<div className="py-0.5">{clock(hover.time, duration)}</div>
				</div>
			)}
		</div>
	);
}

function useLatestImage(url?: string) {
	const [loaded, setLoaded] = useState<string>();
	const wanted = useRef(url);
	const loading = useRef(false);
	useEffect(() => {
		wanted.current = url;
		if (!url) setLoaded(undefined);
		if (!url || loading.current) return;
		const load = (imageUrl: string) => {
			loading.current = true;
			const image = new Image();
			image.onload = () => {
				if (wanted.current) setLoaded(imageUrl);
				next(imageUrl);
			};
			image.onerror = () => next(imageUrl);
			image.src = imageUrl;
		};
		const next = (done: string) => {
			loading.current = false;
			if (wanted.current && wanted.current !== done) load(wanted.current);
		};
		load(url);
	}, [url]);
	return loaded;
}
