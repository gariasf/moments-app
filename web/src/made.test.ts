import assert from "node:assert/strict";
import { test } from "node:test";

process.env.TZ = "Europe/Madrid";
const { madeIn } = await import("./made.ts");

const library = [
	{
		title: "Last of 2025",
		created: "2025-12-31T22:59:59.000000Z",
		sourceName: "Severance S02E07",
		identity: "2025-12-31T22:59:59.000000Z",
	},
	{
		title: "First of 2026",
		created: "2025-12-31T23:00:00.000000Z",
		sourceName: "Severance S02E07",
		identity: "2025-12-31T23:00:00.000000Z",
	},
	{
		title: "Elevator",
		created: "2026-06-01T10:00:00.000000Z",
		sourceName: "Severance S02E07",
		identity: "2026-06-01T10:00:00.000000Z",
	},
	{
		title: "Holiday",
		created: "2026-06-02T10:00:00.000000Z",
		sourcePath: "Videos/Holiday.MOV",
		identity: "2026-06-02T10:00:00.000000Z",
	},
	{ title: "Never saved here", created: "2026-06-03T10:00:00.000000Z" },
];

test("a year's Moments saved and their Sources, in the page's own time zone", () => {
	assert.deepEqual(madeIn(library, 2025), {
		moments: ["Last of 2025"],
		sources: 1,
		busiest: { month: 11, saved: 1 },
	});
	assert.deepEqual(madeIn(library, 2026), {
		moments: ["First of 2026", "Elevator", "Holiday"],
		sources: 2,
		busiest: { month: 5, saved: 2 },
	});
	assert.deepEqual(madeIn(library, 2027), {
		moments: [],
		sources: 0,
		busiest: null,
	});
});

test("a tie between months goes to the earlier one", () => {
	const tied = [
		{
			title: "October",
			created: "2026-10-31T22:59:00.000000Z",
			sourceName: "Arrival",
			identity: "2026-10-31T22:59:00.000000Z",
		},
		{
			title: "April",
			created: "2026-03-31T22:00:00.000000Z",
			sourceName: "Arrival",
			identity: "2026-03-31T22:00:00.000000Z",
		},
	];
	assert.deepEqual(madeIn(tied, 2026).busiest, { month: 3, saved: 1 });
});
