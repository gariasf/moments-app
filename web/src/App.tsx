import { useState } from "react";
import type { Address } from "./address";
import { Library } from "./Library";
import { Retrim } from "./Retrim";
import { Shell } from "./Shell";
import type { Place } from "./SourceBrowser";
import { Stats } from "./Stats";
import { currentAddress, goTo } from "./shellContext";
import { Trimmer } from "./Trimmer";

export function App() {
	const [address, setAddress] = useState(currentAddress);
	const [place, setPlace] = useState<Place>({ path: "" });
	const openRetrim = (title: string, entry: "push" | "replace" = "push") => {
		const retrim: Address = { screen: "retrim", title };
		goTo(retrim, entry);
		setAddress(retrim);
	};
	const closeRetrim = () => {
		if (history.state?.pushed) return history.back();
		goTo({ screen: "library" }, "replace");
		setAddress({ screen: "library" });
	};
	return (
		<Shell
			address={address}
			onRetrim={(title) => openRetrim(title, "replace")}
			onNavigate={(nextAddress, path) => {
				setAddress(nextAddress);
				if (path !== undefined) setPlace({ path });
			}}
		>
			{address.screen === "retrim" && address.title ? (
				<Retrim
					key={address.title}
					title={address.title}
					onClose={closeRetrim}
				/>
			) : address.screen === "library" ? (
				<Library onRetrim={openRetrim} />
			) : address.screen === "stats" ? (
				<Stats />
			) : (
				<Trimmer place={place} />
			)}
		</Shell>
	);
}
