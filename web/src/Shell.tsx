import { cn } from "cn";
import {
	ChartNoAxesColumn,
	HardDrive,
	LayoutGrid,
	type LucideIcon,
	Play,
	Scissors,
	Upload,
	X,
} from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { type Address, readAddress, type Screen } from "./address";
import {
	sharingSetUp as askSharingSetUp,
	listMoments,
	type Moment,
	posterUrl,
} from "./api";
import { MomentPlayer } from "./MomentPlayer";
import { Poster } from "./Poster";
import { goTo, type LeaveGuard, ShellContext } from "./shellContext";
import { type Uploading, uploadProgress } from "./upload";

const stallTimeoutMs = 15_000;

export function Shell({
	address: { screen, title: retrimTitle },
	onNavigate,
	onRetrim,
	children,
}: {
	address: Address;
	onNavigate: (address: Address, path?: string) => void;
	onRetrim: (title: string) => void;
	children: ReactNode;
}) {
	const [menuOpen, setMenuOpen] = useState(false);
	const [library, setLibrary] = useState<Moment[]>();
	const leaveGuard = useRef<LeaveGuard>(undefined);
	const [queue, setQueue] = useState<string[]>([]);
	const playCount = useRef(0);
	const [playing, setPlaying] = useState<{
		titles: string[];
		asQueue: boolean;
		key: number;
	}>();
	const {
		uploading,
		upload,
		cancelUpload,
		uploadError,
		setUploadError,
		uploadCount,
	} = useUpload();
	const toggleQueued = (title: string) =>
		setQueue((titles) =>
			titles.includes(title)
				? titles.filter((other) => other !== title)
				: [...titles, title],
		);
	const [missingTitle, setMissingTitle] = useState<string>();
	const [sharingSetUp, setSharingSetUp] = useState(false);
	useEffect(() => {
		askSharingSetUp()
			.then((sharing) => setSharingSetUp(sharing.setUp))
			.catch(() => {});
	}, []);
	const navigationCount = useRef(0);
	const beginNavigation = () => {
		navigationCount.current++;
		setMenuOpen(false);
		setMissingTitle(undefined);
	};
	const here = (moment?: string): Address => ({
		screen,
		title: retrimTitle,
		moment,
		year: readAddress(location.search).year,
	});
	const play = (titles: string[], asQueue = false) => {
		beginNavigation();
		goTo(here(titles[0]), "push");
		for (const video of document.querySelectorAll("video")) video.pause();
		flushSync(() => setPlaying({ titles, asQueue, key: ++playCount.current }));
	};
	const close = () => {
		setPlaying(undefined);
		if (history.state?.pushed) history.back();
		else goTo(here(), "replace");
	};
	const openFromAddress = async (title: string) => {
		const asked = navigationCount.current;
		const moments = await listMoments().catch(() => undefined);
		if (asked !== navigationCount.current) return;
		if (moments && !moments.some((moment) => moment.title === title)) {
			const showLibrary = () => {
				goTo({ screen: "library" }, "replace");
				onNavigate({ screen: "library" });
				setMissingTitle(title);
			};
			if (!leaveGuard.current) return showLibrary();
			goTo({ screen: "trimmer" }, "replace");
			leaveGuard.current(showLibrary);
		} else
			setPlaying({ titles: [title], asQueue: false, key: ++playCount.current });
	};
	const latestOpenFromAddress = useRef(openFromAddress);
	latestOpenFromAddress.current = openFromAddress;
	useEffect(() => {
		const { moment } = readAddress(location.search);
		if (moment) latestOpenFromAddress.current(moment);
	}, []);
	useEffect(() => {
		const showAddress = () => {
			const address = readAddress(location.search);
			beginNavigation();
			const go = () => {
				onNavigate(address);
				setPlaying(undefined);
				if (address.moment) openFromAddress(address.moment);
			};
			if (address.screen === screen || !leaveGuard.current) return go();
			setPlaying(undefined);
			goTo({ screen }, "push");
			leaveGuard.current(() => {
				goTo(address, "push");
				go();
			});
		};
		addEventListener("popstate", showAddress);
		return () => removeEventListener("popstate", showAddress);
	});
	const sidebar = (
		<Sidebar
			screen={playing ? undefined : screen}
			momentCount={library?.length}
			library={library}
			queue={queue}
			onRemove={(title) =>
				setQueue((titles) => titles.filter((other) => other !== title))
			}
			onClear={() => setQueue([])}
			onPlayQueue={() => play(queue, true)}
			uploading={uploading}
			onCancelUpload={cancelUpload}
			onScreenChange={(nextScreen, path) => {
				beginNavigation();
				setPlaying(undefined);
				const go = () => {
					const address =
						nextScreen === screen ? here() : { screen: nextScreen };
					goTo(address, "push");
					onNavigate(address, path);
				};
				if (nextScreen === screen || !leaveGuard.current) return go();
				goTo({ screen }, "push");
				leaveGuard.current(go);
			}}
		/>
	);
	return (
		<ShellContext
			value={{
				openMenu: () => setMenuOpen(true),
				library,
				setLibrary,
				leaveGuard,
				queue,
				setQueue,
				toggleQueued,
				play,
				uploading,
				upload,
				uploadError,
				setUploadError,
				uploadCount,
				missingTitle,
				sharingSetUp,
				playerOpen: !!playing,
			}}
		>
			<div className="flex min-h-svh">
				<aside className="sticky top-0 hidden h-svh w-60 shrink-0 border-r bg-sidebar md:block">
					{sidebar}
				</aside>
				<Sheet open={menuOpen} onOpenChange={setMenuOpen}>
					<SheetContent side="left" className="bg-sidebar">
						<SheetTitle className="sr-only">Menu</SheetTitle>
						{sidebar}
					</SheetContent>
				</Sheet>
				<div
					className={cn("flex min-w-0 flex-1 flex-col", playing && "hidden")}
				>
					{children}
				</div>
				{playing && (
					<MomentPlayer
						key={playing.key}
						moments={playing.titles.map(
							(title) =>
								library?.find((moment) => moment.title === title) ?? { title },
						)}
						asQueue={playing.asQueue}
						onClose={close}
						onMove={(title) => goTo(here(title), "replace")}
						onRetrim={(title) => {
							beginNavigation();
							setPlaying(undefined);
							if (!leaveGuard.current) return onRetrim(title);
							goTo({ screen }, "replace");
							leaveGuard.current(() => onRetrim(title));
						}}
						queueToggle={
							playing.asQueue
								? undefined
								: {
										queued: queue.includes(playing.titles[0]),
										onToggle: () => toggleQueued(playing.titles[0]),
									}
						}
					/>
				)}
			</div>
		</ShellContext>
	);
}

function Sidebar({
	screen,
	momentCount,
	library,
	queue,
	onRemove,
	onClear,
	onPlayQueue,
	uploading,
	onCancelUpload,
	onScreenChange,
}: {
	screen?: Screen;
	momentCount?: number;
	library?: Moment[];
	queue: string[];
	onRemove: (title: string) => void;
	onClear: () => void;
	onPlayQueue: () => void;
	uploading?: Uploading;
	onCancelUpload: () => void;
	onScreenChange: (screen: Screen, path?: string) => void;
}) {
	return (
		<div className="flex h-full flex-col gap-6 p-3">
			<span className="px-2 pt-2 font-heading text-lg">Moments</span>
			<nav className="flex flex-col gap-0.5 text-sm">
				<SideLink
					icon={LayoutGrid}
					label="Library"
					count={momentCount}
					current={screen === "library"}
					onClick={() => onScreenChange("library")}
				/>
				<SideLink
					icon={Scissors}
					label="Trimmer"
					current={screen === "trimmer"}
					onClick={() => onScreenChange("trimmer")}
				/>
				<SideLink
					icon={ChartNoAxesColumn}
					label="Stats"
					current={screen === "stats"}
					onClick={() => onScreenChange("stats")}
				/>
			</nav>
			<nav aria-labelledby="sources-heading" className="flex flex-col text-sm">
				<h2 id="sources-heading" className={cn(sectionHeading, "px-2 pb-1")}>
					Sources
				</h2>
				<div className="flex flex-col gap-0.5">
					<SideLink
						icon={HardDrive}
						label="Home"
						onClick={() => onScreenChange("trimmer", "")}
					/>
					<SideLink
						icon={Upload}
						label="Uploads"
						onClick={() => onScreenChange("trimmer", "Uploads")}
					/>
				</div>
			</nav>
			<section
				aria-labelledby="queue-heading"
				className="flex min-h-0 flex-col"
			>
				<div className="flex h-6 items-center px-2 pb-1">
					<h2 id="queue-heading" className={sectionHeading}>
						Queue
					</h2>
					{queue.length > 0 && (
						<Button
							variant="ghost"
							size="xs"
							className="-mr-2 ml-auto text-muted-foreground"
							onClick={onClear}
						>
							Clear
						</Button>
					)}
				</div>
				{queue.length === 0 ? (
					<p className="px-2 text-muted-foreground text-xs">
						Add a Moment with the + on its tile. A Queue plays in order, then
						loops.
					</p>
				) : (
					<>
						<ol className="flex min-h-0 flex-col gap-0.5 overflow-y-auto">
							{queue.map((title, index) => (
								<li
									key={title}
									className="flex items-center gap-2 rounded-md py-1 pl-2 hover:bg-accent/50"
								>
									<span className="w-4 shrink-0 text-muted-foreground text-xs tabular-nums">
										{index + 1}
									</span>
									<span className="aspect-video w-10 shrink-0 overflow-hidden rounded-sm bg-black">
										<Poster
											src={posterUrl(
												title,
												library?.find((moment) => moment.title === title)
													?.start,
											)}
											className="size-full object-contain"
										/>
									</span>
									<span
										title={title}
										className="min-w-0 flex-1 truncate text-xs"
									>
										{title}
									</span>
									<Button
										variant="ghost"
										size="icon-xs"
										aria-label={`Remove ${title} from the Queue`}
										className="text-muted-foreground"
										onClick={() => onRemove(title)}
									>
										<X />
									</Button>
								</li>
							))}
						</ol>
						<Button className="mt-2" onClick={onPlayQueue}>
							<Play />
							Play Queue
						</Button>
					</>
				)}
			</section>
			{uploading && (
				<SideUpload uploading={uploading} onCancel={onCancelUpload} />
			)}
		</div>
	);
}

function SideUpload({
	uploading,
	onCancel,
}: {
	uploading: Uploading;
	onCancel: () => void;
}) {
	const { percent, speed, timeLeft } = uploadProgress(uploading);
	return (
		<section
			aria-label="Upload"
			className="mt-auto shrink-0 rounded-lg bg-accent/50 p-3 ring-1 ring-border"
		>
			<div className="flex items-center gap-2 text-xs">
				<Upload className="size-3.5 shrink-0 text-primary" />
				<span
					title={uploading.name}
					className="min-w-0 flex-1 truncate font-semibold"
				>
					{uploading.name}
				</span>
				{uploading.loadedBytes < uploading.totalBytes && (
					<Button
						variant="ghost"
						size="icon-xs"
						aria-label={`Cancel the upload of ${uploading.name}`}
						className="-my-1 -mr-1.5 text-muted-foreground"
						onClick={onCancel}
					>
						<X />
					</Button>
				)}
			</div>
			<div
				role="progressbar"
				aria-label={`Upload of ${uploading.name}`}
				aria-valuenow={percent}
				className="mt-2 h-1 overflow-hidden rounded-full bg-foreground/10"
			>
				<div
					className="h-full bg-primary transition-[width] duration-200"
					style={{ width: `${percent}%` }}
				/>
			</div>
			<p className="mt-1.5 flex justify-between gap-2 text-muted-foreground text-xs tabular-nums">
				<span>
					{percent}%{speed && ` · ${speed}`}
				</span>
				<span>{timeLeft}</span>
			</p>
		</section>
	);
}

function useUpload() {
	const [uploading, setUploading] = useState<Uploading>();
	const [uploadError, setUploadError] = useState("");
	const [uploadCount, setUploadCount] = useState(0);
	const currentRequest = useRef<XMLHttpRequest>(undefined);

	function upload(file: File) {
		setUploadError("");
		setUploading({
			name: file.name,
			loadedBytes: 0,
			totalBytes: file.size,
			elapsedMs: 0,
		});
		const startedAt = performance.now();
		const request = new XMLHttpRequest();
		currentRequest.current = request;
		request.open(
			"POST",
			`/api/uploads?${new URLSearchParams({ name: file.name })}`,
		);
		const cutOff = () => {
			setUploading(undefined);
			setUploadError(
				`The upload of ${file.name} was cut off. Upload it again.`,
			);
		};
		// A proxy on the way can drop the connection without the browser noticing.
		let stallTimer: ReturnType<typeof setTimeout> | undefined;
		const restartStallTimer = () => {
			clearTimeout(stallTimer);
			stallTimer = setTimeout(() => {
				request.abort();
				cutOff();
			}, stallTimeoutMs);
		};
		restartStallTimer();
		request.upload.onprogress = request.upload.onload = (event) => {
			restartStallTimer();
			setUploading({
				name: file.name,
				loadedBytes: event.loaded,
				totalBytes: file.size,
				elapsedMs: performance.now() - startedAt,
			});
		};
		request.onloadend = () => {
			clearTimeout(stallTimer);
			currentRequest.current = undefined;
		};
		request.onload = () => {
			setUploading(undefined);
			if (request.status !== 201) {
				setUploadError(
					request.responseText.trim() ||
						`The upload of ${file.name} failed: ${request.status} ${request.statusText}`,
				);
				return;
			}
			setUploadCount((count) => count + 1);
		};
		request.onerror = cutOff;
		request.send(file);
	}

	function cancelUpload() {
		currentRequest.current?.abort();
		setUploading(undefined);
	}

	return {
		uploading,
		upload,
		cancelUpload,
		uploadError,
		setUploadError,
		uploadCount,
	};
}

const sectionHeading =
	"font-semibold text-muted-foreground text-xs uppercase tracking-wider";

function SideLink({
	icon: Icon,
	label,
	count,
	current,
	onClick,
}: {
	icon: LucideIcon;
	label: string;
	count?: number;
	current?: boolean;
	onClick: () => void;
}) {
	return (
		<button
			type="button"
			aria-current={current ? "page" : undefined}
			onClick={onClick}
			className={cn(
				"flex items-center gap-2.5 rounded-md px-2 py-1.5 text-left font-semibold outline-none focus-visible:ring-3 focus-visible:ring-ring/50",
				current
					? "bg-accent text-accent-foreground"
					: "text-muted-foreground hover:bg-accent/50 hover:text-foreground",
			)}
		>
			<Icon className={cn("size-4", current && "text-primary")} />
			<span className="flex-1">{label}</span>
			{count !== undefined && (
				<span className="font-normal text-muted-foreground text-xs tabular-nums">
					{count}
				</span>
			)}
		</button>
	);
}
