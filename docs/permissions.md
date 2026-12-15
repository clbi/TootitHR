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
- Documents have a visibility: the person and HR (default), also the
  person's managers, or HR only. The person uploads their own documents
  (not HR only); a manager's uploads for a report are visible to managers
  and the person. HR and the uploader delete; HR renames and changes the
  visibility. Every download is written to the audit log.
- Reviews are planned and changed by the person's managers and HR. The
  person writes their preparation; the notes are shared with them; the
  managers' notes are never shown to the person. Goals are kept up to date
  by the person, their managers and HR. The audit log names the changed
  fields of reviews and goals, never their texts.

## Person register fields

`internal/people` decides which parts of a person the API sends, from
`people.Access`:

| Part | Fields | Seen by |
|---|---|---|
| Directory | name, work email and phone, title, unit, manager, location, employment type, status | everyone signed in (former staff: HR and managers only) |
| `employment` | employee number, consultant company, start and end date, emergency contact | managers above the person, the person, HR |
| `private` | personal identity number, birth date, private email and phone, address, bank account | the person and HR |
| `hr` | HR notes, whether the person has an account | HR |

A person changes their own work phone, emergency contact and private
contact details, address and bank account; everything else is changed by
HR. The audit log names the changed fields, never their values.
