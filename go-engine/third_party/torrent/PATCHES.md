# Changes to anacrolix/torrent

This is `github.com/anacrolix/torrent` v1.66.2 without its commands and tests. It is under the
Mozilla Public License 2.0 (see `LICENSE`), and so are the changes, which are in
`../torrent.patch`. `scripts/torrent-library.sh check` proves that there are no others.

| Change | Why |
|---|---|
| `pipeline.go`: each connection keeps 0.4 seconds (at least two round trips) of requests outstanding at its measured speed, and refills at three quarters | Upstream waited until nothing was outstanding, so every connection idled for a round trip per batch. It also sized a batch by the previous batch, which shrank whenever the window moved |
| `HurryRequests`: blocks that are needed soon move from late or slow peers to faster ones. Slow peers get pieces further ahead | One slow peer could hold up the picture |
| Requests go out in piece order without a heap. Pieces that are not needed soon are not requested twice | The heap took most of the CPU time, and moving requests between equal peers wasted data |
| A request for a piece that the ring has dropped is rejected | Upstream closed the connection, so peers that wanted something from us were lost as playback moved on |
| A piece that a peer refuses to send is not requested from it for a while (1 s, then up to 30 s), and other pieces are at once | Upstream never asked a peer for anything again once it had rejected every outstanding request |
| Peers' requests are answered in the order of arrival | Upstream used the random order of a Go map, so a block could wait behind hundreds that were requested later |
| Connections are made before a file is selected | Upstream waits until data is wanted, so the swarm was cold when playback began |
| uTP receive buffer of 4 MiB instead of 1 MiB | A connection is limited to one buffer per round trip |

The library's own tests pass with these changes, apart from three that cover removed functions
(`TestRequestCandidateLimitFor`, `TestMergeRequestCandidates` and `steal-request-grace_test.go`).

To update the library, change `version` in `scripts/torrent-library.sh`, run it with `copy`, resolve
what no longer applies, and run it with `patch`.
