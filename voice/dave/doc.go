// Package dave implements the end-to-end encryption of Fluxer voice calls: the client
// side of DAVE protocol version 2.
//
// A [Session] is one member of the MLS group (RFC 9420) of a call. It takes the
// payloads of the DAVE frames and returns the payloads to send back:
//
//	op 25  SetExternalSender
//	op 24  PrepareEpoch, then KeyPackage for op 26 when the member has to join
//	op 27  ProcessProposals, which returns the payload of op 28
//	op 29  ProcessCommit
//	op 30  ProcessWelcome
//
// After a commit or welcome, [Session.SenderKey] gives the media keys of the new epoch.
// Set the keys of the other members on their [Decryptor] at once, and the own key on the
// [Encryptor] when the server executes the transition with op 22, or right away for
// transition 0.
//
// An error leaves the session as it was. When a commit or welcome for this member fails,
// the group has moved on without it: call [Session.Reset], report the transition with
// op 31 and send a new key package. [ErrNoGroup] from ProcessCommit is no reason to do
// so, the commit is then not for this member.
//
// The group uses the private cipher suite 0xF100: MLKEM768-P256, HKDF-SHA384,
// AES-256-GCM and the composite signature id-MLDSA65-ECDSA-P256-SHA512.
package dave
