# Tasks module: load test (2026-12-26)

Script: `scripts/tasks-load.mjs`. One board, 500 cards in 5 columns, 10 people
for 5 minutes, watched by a desktop browser and a phone-sized one with a 4x
slowed processor. Both browsers were headless Chrome on the server's own
machine (4-core Ryzen 3 laptop, already busy with a full test installation),
so there was no real network in between.

| | Target | Measured |
|---|---|---|
| Service memory, idle | | 2.5 MB |
| Service memory, peak | 64 MB | 13–17 MB over two runs |
| Board shown, desktop | 2 s | 0.4 s |
| Board shown, slowed phone | 4 s | 0.8 s |
| Longest drag pause, desktop | 100 ms | 17 ms |
| Longest drag pause, slowed phone | 100 ms | 67 ms |
| Browser memory (JavaScript heap) | | 5–8 MB |
| Board download | | 63 KB |
| Requests | | 2,791, median 5 ms, 95% under 12 ms |
| Failed requests, lost or doubled cards | 0 | 0 |

The service is now limited to 64 MB; the run at that limit had no restarts.

## Changed because of the test
The first run paused for 0.25 s on desktop and 0.5 s on the phone during a
drag: the drag library forced a fresh layout for every card it slid aside.
Cards no longer slide; columns still do.

Separate single-drag timing on the slowed phone sometimes showed one pause of
about 0.2 s as a drag began. The full runs did not repeat it.

The review fixes made after these runs (leaving a board, the role tick box,
save conflicts, JSON-only requests, user deletion) do not touch loading or
dragging; the load test was not repeated.

## Not tested
- A real phone.
- A slow network.
- More than 500 cards or 10 people.
