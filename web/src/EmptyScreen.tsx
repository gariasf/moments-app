import type { LucideIcon } from "lucide-react";

export function EmptyScreen({
	icon: Icon,
	heading,
	sentence,
}: {
	icon: LucideIcon;
	heading: string;
	sentence: string;
}) {
	return (
		<main className="grid min-h-[70svh] place-items-center p-6 text-center">
			<div className="flex max-w-sm flex-col items-center gap-2">
				<Icon className="mb-2 size-10 text-muted-foreground" />
				<h2 className="font-medium">{heading}</h2>
				<p className="text-balance text-muted-foreground text-sm">{sentence}</p>
			</div>
		</main>
	);
}
