addEventListener("DOMContentLoaded", async () => {
	const engine = new URLSearchParams(location.search).get("engine");
	const post = (body) =>
		fetch(`/results?engine=${engine}`, {
			method: "POST",
			body: JSON.stringify(body),
		});
	const sleep = (milliseconds) =>
		new Promise((resolve) => setTimeout(resolve, milliseconds));
	const until = async (test, what, timeoutMs) => {
		for (const deadline = Date.now() + timeoutMs; !test(); await sleep(50))
			if (Date.now() > deadline) throw new Error(`waited for ${what}`);
	};
	const callRunner = (name, argument) =>
		window.webkit
			? window.webkit.messageHandlers[name].postMessage(argument)
			: window[name](String(argument));
	const opacity = (selector) =>
		Number(getComputedStyle(document.querySelector(selector)).opacity);
	const overlayOpacities = () => ({
		title: opacity(".caption"),
		bar: opacity(".controls"),
	});

	const video = document.querySelector("video");
	const sound = document.querySelector("audio");
	const sounding = () =>
		(!video.paused && !video.muted) || (!!sound && !sound.paused);
	const position = () =>
		sound && !sound.paused ? sound.currentTime : video.currentTime;
	let playedSeconds = 0;
	let watchedLoops = 0;
	let hiddenLoops = 0;
	let hiddenSeconds = 0;
	let silentWhileHidden = false;
	let lastPosition = 0;
	function sample() {
		const now = position();
		let movedSeconds = now - lastPosition;
		const wrapped = movedSeconds < -video.duration / 2;
		if (wrapped) movedSeconds += video.duration;
		movedSeconds = Math.max(movedSeconds, 0);
		lastPosition = now;
		playedSeconds += movedSeconds;
		if (!document.hidden) {
			if (wrapped) watchedLoops++;
			return;
		}
		hiddenSeconds += movedSeconds;
		if (wrapped) hiddenLoops++;
		silentWhileHidden ||= !sounding();
	}
	setInterval(sample, 100);
	let reported;
	document.addEventListener("visibilitychange", () => {
		if (!document.hidden) return;
		sample();
		reported = { playedSeconds, loops: watchedLoops };
	});
	const hideWhile = async (whileHidden) => {
		// As iOS does on lock, which may come before the page hears it is hidden.
		if (!video.muted) video.pause();
		await callRunner("setHidden", true);
		await until(() => document.hidden, "the page hidden", 5_000);
		await whileHidden();
		sample();
		await callRunner("setHidden", false);
		await until(() => !document.hidden, "the page shown again", 5_000);
	};

	try {
		await until(() => video.currentTime > 0.5, "the Moment to start", 15_000);
		const start = {
			muted: video.muted,
			startButton: !document.querySelector(".start").hidden,
			hint: !document.querySelector(".hint").hidden,
			...overlayOpacities(),
			titleText: document.querySelector("h1").textContent,
		};
		const pictureInPictureButton = !!document.querySelector(
			'.controls button[aria-label="Picture in Picture"]:not([hidden])',
		);
		const metadata = navigator.mediaSession?.metadata;
		const mediaSession = {
			title: metadata?.title,
			artwork: metadata?.artwork[0]?.src,
		};
		await until(() => watchedLoops >= 2, "two Loops", 20_000);
		const afterOpening = overlayOpacities();
		await callRunner("tap", ".stage");
		await until(() => !video.muted, "sound on after a tap", 5_000);
		await sleep(1000);
		const afterTap = { muted: video.muted, paused: video.paused };
		await callRunner("tap", ".stage");
		await sleep(700);
		const shown = overlayOpacities();
		await sleep(3500);
		const hiddenAgain = overlayOpacities();
		await hideWhile(() => sleep(video.duration * 1000 + 1500));
		const hidden = {
			seconds: hiddenSeconds,
			loops: hiddenLoops,
			silent: silentWhileHidden,
		};
		await sleep(500);
		const returned = {
			paused: video.paused,
			muted: video.muted,
			soundPlaying: !!sound && !sound.paused,
		};
		await sleep(1500);
		let forgotAtMs;
		await hideWhile(async () => {
			await sleep(1500);
			forgotAtMs = Date.now();
			await fetch(`/forget?engine=${engine}`, { method: "POST" });
			await until(
				() => !document.querySelector("video"),
				"the dead page while hidden",
				(video.duration + 5) * 1000,
			);
		});
		const deadPage = new DOMParser().parseFromString(
			await (await fetch("/")).text(),
			"text/html",
		);
		await post({
			results: {
				start,
				pictureInPictureButton,
				mediaSession,
				afterOpening,
				afterTap,
				shown,
				hiddenAgain,
				hidden,
				returned,
				...reported,
				dead: {
					seconds: (Date.now() - forgotAtMs) / 1000,
					sameBody: document.body.innerHTML === deadPage.body.innerHTML,
					title: document.title,
					soundPlaying: !!sound && !sound.paused,
				},
			},
		});
	} catch (error) {
		await post({ error: `${error} ${error?.stack ?? ""}` });
	}
});
