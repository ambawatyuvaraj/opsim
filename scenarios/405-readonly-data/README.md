# 405-readonly-data — Sessions DB crash: 'Read-only file system' — the hardening went one mount too far (junior)

The security sweep set readOnly on every volume mount it found. Databases write. That's the job.
