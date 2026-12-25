# Traceability

Epic: a2p-yxe. The first bead implements the requirement; the others prove it end to end. a2p-yxe.5 reviews them all.

| Capability | Requirement | Beads |
|---|---|---|
| capacity-cache | Execution of a cache | a2p-yxe.2, a2p-yxe.3 |
| capacity-requests | Accepted requests return to GitHub | a2p-yxe.1, a2p-yxe.3 |
| checkout-delivery | Argo CD keeps reading the checkout | a2p-yxe.2, a2p-yxe.3 |
| checkout-delivery | Argo CD not answering | a2p-yxe.2, a2p-yxe.3 |
| checkout-delivery | Delivery is observed from revisions | a2p-yxe.2, a2p-yxe.3 |
| checkout-delivery | Requested Capacity is kept apart | a2p-yxe.2, a2p-yxe.3 |
| checkout-delivery | Synchronisation failure | a2p-yxe.2, a2p-yxe.3 |
| gitops-source | A GitLab broken by a commit can be repaired | a2p-yxe.2, a2p-yxe.3 |
| gitops-source | A merge is applied within two minutes | a2p-yxe.3 |
| gitops-source | A new GitLab cannot erase what was requested | a2p-yxe.1, a2p-yxe.3 |
| gitops-source | An empty cluster starts by itself | a2p-yxe.2, a2p-yxe.3 |
| gitops-source | Argo CD has a read-only identity of its own | a2p-yxe.1, a2p-yxe.3 |
| gitops-source | Argo CD not answering | a2p-yxe.2, a2p-yxe.3 |
| gitops-source | Delivery is observed from revisions | a2p-yxe.2, a2p-yxe.3 |
| gitops-source | GitHub's main goes to GitLab by a merge | a2p-yxe.1, a2p-yxe.3 |
| gitops-source | GitLab is Argo CD's only source | a2p-yxe.2, a2p-yxe.3 |
| gitops-source | GitLab's absence changes nothing | a2p-yxe.3 |
| gitops-source | GitLab's volume outlives its Application | a2p-yxe.2, a2p-yxe.3 |
| gitops-source | Requested Capacity is kept apart | a2p-yxe.2, a2p-yxe.3 |
| gitops-source | Synchronisation failure | a2p-yxe.2, a2p-yxe.3 |
| gitops-source | The credential is renewed without a gap | a2p-yxe.1, a2p-yxe.3 |
