# Directory identity validation

## Alternate UPN suffixes

From Directory and Exchange, read a disposable AD source, open its domain in the directory tree, and choose **Add UPN suffix**. Use an isolated forest on a private test network, never a customer domain. Snapshot lab VMs before work.

1. Record the forest's alternate suffix list and a test user's UPN independently on a DC.
2. Preview a new suffix. Verify the full forest configuration DN, designated DC, old list and new list. Cancel and verify nothing changed.
3. Preview again and confirm. Verify the new suffix on the Domain Naming Master and then on a second DC after normal replication. Verify the previous suffixes and test user's UPN are unchanged.
4. Re-preview the same suffix and a built-in domain DNS name: neither should offer a change. Try an invalid suffix, a read-only account, an unreachable naming master and an intervening suffix change after preview. Confirm there is no overwrite and a fresh read is required where the result is uncertain.

## Separate trust creation follow-up

Trust creation is **not implemented by this change**. Do not run these tests on real domains. Use two independent disposable forests, administrator identities scoped to each forest, no route to production, and a separate member computer for Kerberos verification. Establish supported trust type and explicit direction before any changes. Verify name resolution, functional levels, permissions and existing trust configuration without writing. Require approval of the named endpoints and direction. Preserve selective authentication and SID filtering; never enable broad access as a temporary fallback. Do not persist secrets. Verify both sides and actual permitted and denied sign-ins. Test denied administration, failed resolution, duplicates, one-sided failure and retries. A partial result is not a verified trust and must never cause automatic deletion of an existing relationship.
