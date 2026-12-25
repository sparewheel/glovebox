// Package protocol implements the glovebox wire format, specified in
// docs/PROTOCOL.md. It knows nothing about networking or storage.
//
// The package has three layers:
//   - frames and the handshake: frame.go, handshake.go
//   - arguments inside a frame payload: codec.go
//   - typed messages: request.go, reply.go, and collection_request.go,
//     collection_reply.go for collections
//
// All argument checks live in DecodeRequest and EncodeRequest, so the client
// and the server accept and reject the same requests.
package protocol
