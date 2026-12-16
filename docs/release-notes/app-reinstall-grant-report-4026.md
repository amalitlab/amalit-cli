# `app reinstall` shows the install report

`hadron app reinstall` now prints what the reinstall did with grant requests:
the pending grants it wrote, those already pending, and those skipped.

- The report is filled only for a person acting as themselves who manages the
  App. Everyone else gets empty lists, so an empty report does not mean nothing
  was written.
- The server keeps no copy, so the report cannot be fetched again. The pending
  grants are still listed by `hadron team grant app-list <app-ref>`.
- `--json` keeps `app` and `status` and adds `grantRequestsStatus` and, when a
  report came back, `grantRequests`.
- Against a server without the report, the reinstall still happens and
  `grantRequestsStatus` is `unavailable`.
