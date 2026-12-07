import { Menu } from "lucide-react";
import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { useShell } from "./shellContext";

export function Toolbar({ children }: { children: ReactNode }) {
	const { openMenu } = useShell();
	return (
		<header className="sticky top-0 z-10 flex h-14 shrink-0 items-center gap-2 border-b bg-background px-4">
			<Button
				variant="ghost"
				size="icon"
				aria-label="Menu"
				className="-ml-1.5 md:hidden"
				onClick={openMenu}
			>
				<Menu />
			</Button>
			{children}
		</header>
	);
}
