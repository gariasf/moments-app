import { cn } from "cn";

export function KeyHint({
	children,
	className,
}: {
	children: React.ReactNode;
	className?: string;
}) {
	return (
		<kbd
			aria-hidden
			className={cn(
				"rounded bg-foreground/10 px-1 font-normal font-sans text-[10px] text-muted-foreground pointer-coarse:hidden",
				className,
			)}
		>
			{children}
		</kbd>
	);
}
