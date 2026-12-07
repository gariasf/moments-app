import {
	Download,
	Ellipsis,
	Link2,
	ListMinus,
	ListPlus,
	Pencil,
	Play,
	Scissors,
	Trash2,
} from "lucide-react";
import { useState } from "react";
import {
	AlertDialog,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { deleteMoment, fileUrl, renameMoment } from "./api";
import { plural } from "./format";
import { ShareDialog } from "./ShareDialog";
import { endsText, liveLinks, type ShareLink } from "./shareLinks";
import { useShell } from "./shellContext";

export function MomentMenu({
	title,
	queued,
	onPlay,
	onToggleQueue,
	onRetrim,
	retrimOnItsWay = false,
	saved,
	links = [],
	onChanged,
}: {
	title: string;
	retrimOnItsWay?: boolean;
	saved: boolean;
	links?: ShareLink[];
	queued: boolean;
	onPlay: () => void;
	onToggleQueue: () => void;
	onRetrim?: () => void;
	onChanged: (renamedTo?: string) => void;
}) {
	const [dialog, setDialog] = useState<"rename" | "delete" | "share">();
	const { sharingSetUp } = useShell();
	const [problem, setProblem] = useState("");
	const [busy, setBusy] = useState(false);
	const live = liveLinks(links);

	async function change(request: () => Promise<string | undefined>) {
		setBusy(true);
		setProblem("");
		try {
			const renamedTo = await request();
			setDialog(undefined);
			onChanged(renamedTo);
		} catch (error) {
			setProblem((error as Error).message);
		} finally {
			setBusy(false);
		}
	}

	const showDialog = (shown: "rename" | "delete" | "share") => {
		setProblem("");
		setDialog(shown);
	};

	return (
		<>
			<DropdownMenu>
				<DropdownMenuTrigger
					render={
						<Button
							variant="ghost"
							size="icon-sm"
							aria-label={`More for ${title}`}
							className="-mt-1 -mr-1.5 text-muted-foreground"
						/>
					}
				>
					<Ellipsis />
				</DropdownMenuTrigger>
				<DropdownMenuContent align="end" className="w-auto">
					<DropdownMenuItem onClick={onPlay}>
						<Play />
						Play
					</DropdownMenuItem>
					<DropdownMenuItem onClick={onToggleQueue}>
						{queued ? <ListMinus /> : <ListPlus />}
						{queued ? "Remove from Queue" : "Add to Queue"}
					</DropdownMenuItem>
					<DropdownMenuItem onClick={() => showDialog("rename")}>
						<Pencil />
						Rename
					</DropdownMenuItem>
					<DropdownMenuItem
						disabled={!onRetrim || retrimOnItsWay}
						onClick={onRetrim}
					>
						<Scissors />
						Re-trim
						{(!onRetrim || retrimOnItsWay) && (
							<span className="text-xs">
								· {onRetrim ? "one is on its way" : "not saved by Moments"}
							</span>
						)}
					</DropdownMenuItem>
					{sharingSetUp && (
						<DropdownMenuItem
							disabled={!saved}
							onClick={() => showDialog("share")}
						>
							<Link2 />
							Share
							{!saved && (
								<span className="text-xs">· not saved by Moments</span>
							)}
							{live.length > 0 && (
								<span className="text-muted-foreground text-xs">
									· {live.length} live
								</span>
							)}
						</DropdownMenuItem>
					)}
					<DropdownMenuItem
						render={<a href={`${fileUrl(title)}?download`} download />}
					>
						<Download />
						Download
					</DropdownMenuItem>
					<DropdownMenuSeparator />
					<DropdownMenuItem
						variant="destructive"
						disabled={retrimOnItsWay}
						onClick={() => showDialog("delete")}
					>
						<Trash2 />
						Delete
						{retrimOnItsWay && (
							<span className="text-xs">· after its re-trim</span>
						)}
					</DropdownMenuItem>
				</DropdownMenuContent>
			</DropdownMenu>

			<Dialog
				open={dialog === "rename"}
				onOpenChange={(isOpen) => !isOpen && setDialog(undefined)}
			>
				<DialogContent>
					<form
						className="grid gap-4"
						onSubmit={(event) => {
							event.preventDefault();
							const asked = new FormData(event.currentTarget).get("title");
							change(
								async () => (await renameMoment(title, asked as string)).title,
							);
						}}
					>
						<DialogHeader>
							<DialogTitle>Rename Moment</DialogTitle>
						</DialogHeader>
						<Input
							name="title"
							defaultValue={title}
							aria-label="Title"
							autoFocus
							onFocus={(event) => event.currentTarget.select()}
						/>
						{problem && (
							<p role="alert" className="text-destructive text-sm">
								{problem}
							</p>
						)}
						<DialogFooter>
							<Button
								type="button"
								variant="outline"
								onClick={() => setDialog(undefined)}
							>
								Cancel
							</Button>
							<Button type="submit" disabled={busy}>
								Rename
							</Button>
						</DialogFooter>
					</form>
				</DialogContent>
			</Dialog>

			<ShareDialog
				title={title}
				open={dialog === "share"}
				onOpenChange={(isOpen) => {
					if (isOpen) return;
					setDialog(undefined);
					onChanged();
				}}
			/>

			<AlertDialog
				open={dialog === "delete"}
				onOpenChange={(isOpen) => !isOpen && setDialog(undefined)}
			>
				<AlertDialogContent>
					<AlertDialogHeader>
						<AlertDialogTitle>Delete this Moment?</AlertDialogTitle>
						<AlertDialogDescription>
							“{title}” is deleted from Home/Moments. This can't be undone.
						</AlertDialogDescription>
					</AlertDialogHeader>
					{live.length > 0 && (
						<p className="flex gap-2 rounded-md bg-muted px-3 py-2 text-sm">
							<Link2 className="mt-0.5 size-4 shrink-0" />
							<span>{endsText(live)}</span>
						</p>
					)}
					{problem && (
						<p role="alert" className="text-destructive text-sm">
							{problem}
						</p>
					)}
					<AlertDialogFooter>
						<AlertDialogCancel>Cancel</AlertDialogCancel>
						<Button
							variant="destructive"
							disabled={busy}
							onClick={() =>
								change(() =>
									deleteMoment(title).then(
										() => undefined,
										(error: Error & { status?: number }) => {
											throw error.status === 503
												? new Error(
														"Not deleted. Cloudflare can't be reached, so its share links would keep playing. Try again once the internet is back.",
													)
												: error;
										},
									),
								)
							}
						>
							{live.length === 0
								? "Delete"
								: busy
									? "Revoking its links…"
									: `Delete and end ${plural(live.length, "share link")}`}
						</Button>
					</AlertDialogFooter>
				</AlertDialogContent>
			</AlertDialog>
		</>
	);
}
