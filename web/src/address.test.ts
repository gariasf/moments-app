import assert from "node:assert/strict";
import { test } from "node:test";
import { readAddress, urlOf } from "./address.ts";

test("the Library is the bare address", () => {
	assert.equal(urlOf({ screen: "library" }), "/");
	assert.deepEqual(readAddress(""), { screen: "library" });
});

test("a Moment playing puts its title in the address, encoded", () => {
	const title = "Interstellar – docking & 50% / no?";
	const url = urlOf({ screen: "library", moment: title });
	assert.equal(
		url,
		"/?moment=Interstellar+%E2%80%93+docking+%26+50%25+%2F+no%3F",
	);
	assert.deepEqual(readAddress(url.slice(1)), {
		screen: "library",
		moment: title,
	});
});

test("the Trimmer shows in the address, with or without a Moment over it", () => {
	assert.equal(urlOf({ screen: "trimmer" }), "/?screen=trimmer");
	assert.deepEqual(readAddress("?screen=trimmer"), { screen: "trimmer" });
	assert.equal(
		urlOf({ screen: "trimmer", moment: "Docking" }),
		"/?screen=trimmer&moment=Docking",
	);
	assert.deepEqual(readAddress("?screen=trimmer&moment=Docking"), {
		screen: "trimmer",
		moment: "Docking",
	});
});

test("Stats show in the address with their year, and a Moment over them", () => {
	assert.equal(urlOf({ screen: "stats" }), "/?screen=stats");
	assert.deepEqual(readAddress("?screen=stats"), { screen: "stats" });
	assert.equal(
		urlOf({ screen: "stats", year: 2025, moment: "Docking" }),
		"/?screen=stats&moment=Docking&year=2025",
	);
	assert.deepEqual(readAddress("?screen=stats&moment=Docking&year=2025"), {
		screen: "stats",
		moment: "Docking",
		year: 2025,
	});
	assert.deepEqual(readAddress("?screen=stats&year=last"), {
		screen: "stats",
	});
	assert.deepEqual(readAddress("?year=2025"), { screen: "library" });
});

test("the re-trim screen shows in the address with its Moment's title", () => {
	assert.equal(
		urlOf({ screen: "retrim", title: "Docking & 50%" }),
		"/?screen=retrim&title=Docking+%26+50%25",
	);
	assert.deepEqual(readAddress("?screen=retrim&title=Docking+%26+50%25"), {
		screen: "retrim",
		title: "Docking & 50%",
	});
	assert.deepEqual(readAddress("?screen=retrim"), { screen: "library" });
	assert.deepEqual(readAddress("?title=Docking"), { screen: "library" });
});

test("a Moment playing over the re-trim screen keeps the Re-trim's title", () => {
	const url = urlOf({ screen: "retrim", title: "Docking", moment: "Launch" });
	assert.equal(url, "/?screen=retrim&title=Docking&moment=Launch");
	assert.deepEqual(readAddress(url.slice(1)), {
		screen: "retrim",
		title: "Docking",
		moment: "Launch",
	});
});

test("an address naming no screen the app has, or an empty title, opens the Library", () => {
	assert.deepEqual(readAddress("?screen=settings"), { screen: "library" });
	assert.deepEqual(readAddress("?moment="), { screen: "library" });
});
