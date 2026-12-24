# Security

Please do not report vulnerabilities as a public issue. Use
[Report a vulnerability](https://github.com/Dschonas04/mailr/security/advisories/new) instead.

Only the latest version is supported.

What Mailr does and does not protect:

- Mailbox passwords are encrypted with AES-256-GCM. Messages, index and database are not encrypted.
- HTML mail is shown in a sandboxed frame without scripts; remote images load only on request.
- OpenPGP private keys are encrypted the same way. Decryption happens where Mailr runs, not in the browser. Drafts are not encrypted.
- The calendar subscription address is a secret: whoever knows it can read all appointments.
- Keys for assistants are bound to one account. They cannot send or delete.
