# Permissions

TootitHR has three roles on the user account, plus the manager relation
between persons.

| Who | Sees | Changes |
|---|---|---|
| Everyone signed in | their own record, absences, checklists and documents; the staff directory (name, title, unit, manager, work email and phone) | their own contact details and absence requests |
| Manager | also the records, absences, checklists and reviews of the persons who report to them, directly or further down | approves or rejects absence for their reports; their part of checklists and reviews |
| HR staff (`hr`) | all HR data | all HR data |
| Admin (`admin`) | accounts, settings, backups, audit log | accounts and settings. Admin alone gives no access to HR data beyond the directory; make the person HR too if needed. |

Rules:

- An object the caller may not see is reported as 404, not 403.
- Every change to HR data is written to the audit log in the same
  transaction, with who, what and the changed fields (never document
  contents or sensitive values such as personal identity numbers).
- Sensitive fields (personal identity number, salary, bank account, health
  related absence notes) are shown only to HR and the person themselves.
- Admins and HR read the audit log.
