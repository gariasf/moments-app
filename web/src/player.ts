// Imports by .ts path only: web/checks/trimmer.html loads this file on its own.
import { getJSON } from "./api.ts";

export type Probe = {
	duration: number;
	codecs?: string;
	frameRate?: number;
	cantPlay?: string;
	audioTracks?: AudioTrack[];
};

export type AudioTrack = {
	language?: string;
	codec: string;
	channels: number;
	default?: boolean;
};

const AHEAD_SECONDS = 30;

const HOLD_MS = 700;

export type Playback = {
	seek(time: number): void;
	playhead(): number;
	jump(seconds: number): void;
	step(frames: number): void;
	loop(start?: number, end?: number): void;
	hold(time: number, from: number, start?: number, end?: number): void;
	switchAudio(track: number): void;
	stop(): void;
};

export function playSource(
	video: HTMLVideoElement,
	path: string,
	onProblem: (message: string) => void,
	onFrame?: (time: number) => void,
	onOpen?: (probe: Probe) => void,
): Playback {
	const stop = new AbortController();
	const fail = (message: string) => {
		if (stop.signal.aborted) return;
		stop.abort();
		onProblem(message);
	};
	const mediaSource = new MediaSource();
	video.src = URL.createObjectURL(mediaSource);
	// Called while the owner's click still counts, or Safari won't play it with sound.
	video.play().catch(() => {});
	video.addEventListener(
		"error",
		() =>
			fail(
				`The browser can't play this Source: MediaError ${video.error?.code} ${video.error?.message ?? ""}`.trim(),
			),
		{ signal: stop.signal },
	);

	let frameLength = 0;
	// By its middle: aimed at a frame's own time, Chrome can show the frame before.
	let aim = 0;
	let held = false;
	let resume = false;
	let again: ReturnType<typeof setTimeout> | undefined;
	const dontResume = () => {
		clearTimeout(again);
		resume = false;
	};
	// By mediaTime, never a count of callbacks: WebKit skips some.
	video.requestVideoFrameCallback(function frame(_, { mediaTime }) {
		if (stop.signal.aborted) return;
		if (!video.seeking && !replacing) {
			aim = mediaTime + frameLength / 2;
			if (!held) loopBack();
		}
		onFrame?.(mediaTime);
		video.requestVideoFrameCallback(frame);
	});
	video.addEventListener(
		"play",
		() => {
			if (video.paused) return;
			held = false;
			dontResume();
			loopBack();
		},
		{ signal: stop.signal },
	);

	let type = "";
	const opened = (async () => {
		const [probe] = await Promise.all([
			getJSON<Probe>(
				`/api/source?${new URLSearchParams({ path })}`,
				stop.signal,
			),
			once(mediaSource, "sourceopen", stop.signal),
		]);
		if (probe.cantPlay)
			throw new Error(`The Trimmer can't play this Source: ${probe.cantPlay}.`);
		type = `video/mp4; codecs="${probe.codecs}"`;
		const buffer = mediaSource.addSourceBuffer(type);
		mediaSource.duration = probe.duration; // Once, before any seek.
		frameLength = probe.frameRate ? 1 / probe.frameRate : 0;
		aim = frameLength / 2;
		onOpen?.(probe);
		return buffer;
	})();
	opened.catch((error: Error) => fail(error.message));

	let stream = new AbortController();
	let task = Promise.resolve();
	let replacing = false;
	let audio = "";
	let looping: { start: number; end: number } | undefined;
	const streamFrom = (from: number) => {
		stream.abort();
		stream = new AbortController();
		const signal = AbortSignal.any([stop.signal, stream.signal]);
		replacing = true;
		const previous = task;
		task = (async () => {
			await previous;
			const buffer = await opened;
			signal.throwIfAborted();
			// remove() first: it reopens an ended MediaSource, and abort() then drops the half-read fragment.
			await settled(buffer, signal);
			buffer.remove(0, Number.POSITIVE_INFINITY);
			await settled(buffer, signal);
			buffer.abort();
			const response = await fetch(
				`/api/source/stream?${new URLSearchParams({ path, from: String(from), audio })}`,
				{ signal },
			);
			if (!response.ok || !response.body)
				throw new Error((await response.text()).trim());
			const carries = response.headers.get("Content-Type") ?? type;
			if (carries !== type) {
				buffer.changeType(carries);
				type = carries;
			}
			const reader = response.body.getReader();
			for (;;) {
				const { done, value } = await reader.read();
				if (done) break;
				await append(video, buffer, value, signal);
				if (replacing) arrive(from);
				// No further than a loop's end, or the browser frees the loop's start.
				else
					while (
						ahead(video) > AHEAD_SECONDS ||
						(looping && buffered(video, looping.end))
					)
						await once(video, "timeupdate", signal);
			}
			// A time past the last frame never arrives, so it goes to the last frame.
			const ranges = video.buffered;
			if (replacing && ranges.length)
				arrive(ranges.end(ranges.length - 1) - frameLength / 2);
			mediaSource.endOfStream();
		})().catch((error: Error) => {
			if (!signal.aborted) fail(error.message);
		});
	};
	// Only once the buffer holds the frame: WebKit can end an earlier seek on the next keyframe.
	const arrive = (from: number) => {
		if (!video.buffered.length) return;
		const to = Math.max(from, video.buffered.start(0) + frameLength / 2);
		if (!buffered(video, to)) return;
		replacing = false;
		video.currentTime = aim = to;
	};
	streamFrom(0);

	const seek = (time: number) => {
		if (Number.isNaN(video.duration)) return;
		aim = Math.min(Math.max(time, 0), video.duration - frameLength / 2);
		if (replacing || !buffered(video, aim)) streamFrom(aim);
		else video.currentTime = aim;
	};
	// A millisecond into the start's frame, not its middle: Chrome skips a frame left half its time.
	const loopBack = (always = false) => {
		if (!looping || (!always && looping.start <= aim && aim < looping.end))
			return false;
		seek(looping.start + 0.001);
		return true;
	};
	const seekTo = (time: number) => {
		dontResume();
		seek(time);
	};
	return {
		seek: seekTo,
		playhead: () => aim,
		jump: (seconds) => seekTo(aim + seconds),
		step: (frames) => seekTo(aim + frames * frameLength),
		loop: (start, end) => {
			const was = looping;
			looping =
				start === undefined || end === undefined ? undefined : { start, end };
			if (was?.start === looping?.start && was?.end === looping?.end) return;
			if (!looping) dontResume();
			if (loopBack(!was)) video.play().catch(() => {});
		},
		hold: (time, from, start, end) => {
			resume ||= !video.paused;
			held = true;
			if (looping && start !== undefined && end !== undefined)
				looping = { start, end };
			video.pause();
			seek(time + frameLength / 2);
			clearTimeout(again);
			if (resume)
				again = setTimeout(() => {
					seek(from + 0.001);
					video.play().catch(() => {});
				}, HOLD_MS);
		},
		switchAudio: (track) => {
			audio = String(track);
			streamFrom(aim);
		},
		stop: () => {
			dontResume();
			stop.abort();
			URL.revokeObjectURL(video.src);
			video.removeAttribute("src");
			video.load();
		},
	};
}

export function toggle(video: HTMLVideoElement | null) {
	if (video?.paused) video.play().catch(() => {});
	else video?.pause();
}

async function append(
	video: HTMLVideoElement,
	buffer: SourceBuffer,
	chunk: Uint8Array<ArrayBuffer>,
	signal: AbortSignal,
) {
	for (;;) {
		try {
			buffer.appendBuffer(chunk);
			return await settled(buffer, signal);
		} catch (error) {
			if ((error as DOMException).name !== "QuotaExceededError") throw error;
			await once(video, "timeupdate", signal);
		}
	}
}

// By updating, not one updateend: an earlier operation's can come late.
async function settled(buffer: SourceBuffer, signal: AbortSignal) {
	while (buffer.updating) await once(buffer, "updateend", signal);
}

function ahead(video: HTMLVideoElement) {
	const { buffered, currentTime } = video;
	return buffered.length ? buffered.end(buffered.length - 1) - currentTime : 0;
}

function buffered({ buffered }: HTMLVideoElement, time: number) {
	for (let i = 0; i < buffered.length; i++)
		if (buffered.start(i) <= time && time < buffered.end(i)) return true;
	return false;
}

function once(target: EventTarget, type: string, signal: AbortSignal) {
	return new Promise<void>((resolve, reject) => {
		signal.throwIfAborted();
		const aborted = () => reject(signal.reason);
		signal.addEventListener("abort", aborted, { once: true });
		target.addEventListener(
			type,
			() => {
				signal.removeEventListener("abort", aborted);
				resolve();
			},
			{ once: true, signal },
		);
	});
}
