// Package qr makes the QR code of an address that a person opens on another
// device (item A15 of the security architecture plan, proposal P8): the
// sign-in address that a Worker shows while it registers (epic E2) and the
// address of `minion login` (epic E8), and the invitation code that a phone
// scans to join the Hub (the Hub's Add worker and Show code answers).
//
// [Encode] returns the code of a text at error correction level M, the level
// NetBird's login uses. A [Code] is handed out in three forms:
//
//   - [Code.Matrix]: the modules as a bit matrix, for the Worker's local API,
//     from which the tray and the Android app draw the code themselves;
//   - [Code.Terminal]: the code drawn with half-block characters, two module
//     rows per line, with its quiet zone, for a terminal;
//   - [Code.SVG]: an SVG image, black on white, with its quiet zone, that the
//     Hub's pages put inline.
//
// The encoder is rsc.io/qr, the one NetBird's login reaches through
// github.com/mdp/qrterminal/v3; the half-block drawing follows qrterminal's.
//
// Owner: epic E2 of the security architecture plan (item A15).
package qr
