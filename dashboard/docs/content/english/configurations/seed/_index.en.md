---
title: "Seeds"
weight: 2
---

A seed is a site or URL for harvesting. Its [entity](../entity) is optional.
Create one or more seeds directly in the seed list to leave them unassigned,
or create them from an entity to preselect it. Review any duplicate-domain
warnings. A seed can belong to crawl jobs and run without an entity.

Use the move action on a saved seed to assign, change or detach its entity.
Save or revert pending edits first. Detaching preserves job assignments and
records the former entity ID as a label. An unassigned seed uses job and seed
annotations without any entity overrides.

## Discovered seeds

Open **Configuration → Discovered seeds** to browse out-of-scope sites,
newest first. Search by exact hostname or expand a row to inspect its origin.
Discoveries are separate from configured seeds and cannot be crawled directly.

Select one or more rows and choose **Create seeds**. Optionally assign an entity
and crawl jobs to the selection. Each saved seed gets a new ID, even when
another seed has the same hostname. Creation does not start a crawl.

If you can delete discoveries, the dashboard removes each successfully saved
discovery. Otherwise it remains available on refresh. A cleanup error leaves
the configured seed intact. If a save is unconfirmed, check the seed list
before trying again to avoid creating a duplicate.

**Delete** removes a discovery without changing configured seeds. A site may
be rediscovered later.
