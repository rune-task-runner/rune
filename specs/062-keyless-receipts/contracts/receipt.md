# Contract: The Keyless Envelope

The receipt (the in-toto statement and its predicate, format version 1) is unchanged. A keyless
receipt wraps it in a Sigstore bundle instead of a bare DSSE envelope.

A receipt file, and a line of a note, is one line of compact JSON followed by a line break:

```json
{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","verificationMaterial":{"certificate":{"rawBytes":"MIIC..."},"tlogEntries":[{"logIndex":"...","logId":{"keyId":"..."},"kindVersion":{"kind":"dsse","version":"0.0.1"},"integratedTime":"...","inclusionPromise":{"signedEntryTimestamp":"..."},"inclusionProof":{...},"canonicalizedBody":"..."}],"timestampVerificationData":{...}},"dsseEnvelope":{"payload":"eyJfdHlwZSI6...","payloadType":"application/vnd.in-toto+json","signatures":[{"sig":"MEUC..."}]}}
```

| Part | Rule |
|---|---|
| `mediaType` | `application/vnd.dev.sigstore.bundle.v0.3+json` when Rune writes it; any Sigstore bundle media type is read |
| `verificationMaterial.certificate` | the leaf certificate the public certificate authority issued for the job's identity |
| `verificationMaterial.tlogEntries` | at least one entry of the transparency log, for this envelope |
| `verificationMaterial.timestampVerificationData` | present when the instance's signing configuration lists a timestamp authority |
| `dsseEnvelope.payloadType` | `application/vnd.in-toto+json` |
| `dsseEnvelope.payload` | the statement of spec 060, byte for byte what a keyed receipt carries |
| `dsseEnvelope.signatures` | one ECDSA P-256 signature over DSSE's pre-authentication encoding, by the certified key |

Readers decide the kind by the top-level `mediaType` field: present means a bundle, absent means
spec 060's DSSE envelope. A Rune older than this feature reads a bundle line as malformed.

The certificate's identity is its subject alternative name (a URI for a workflow, an email for a
person), and its issuer is the Fulcio OIDC issuer extension. For a GitHub Actions job the
identity is `https://github.com/OWNER/REPO/.github/workflows/FILE@REF` (for a reusable workflow,
the reusable workflow's path and ref), and the issuer is
`https://token.actions.githubusercontent.com`.

The transparency log publishes the certificate and the digests and signature of the envelope,
never the payload.
