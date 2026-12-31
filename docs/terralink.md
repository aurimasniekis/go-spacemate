# Terraform

Spaces, members, channels, settings and webhooks can be managed with Terraform
through TerraLink. SpaceMate has no provider of its own. The page Settings,
Terraform has the address for the provider block, and every attribute with an
example.

| Resource | |
| -------- | --- |
| `tl_spacemate_space` | a connected space |
| `tl_spacemate_space_member` | who takes part, and as what |
| `tl_spacemate_channel` | a Slack or Discord channel, Telegram group or topic |
| `tl_spacemate_settings` | one section of the settings, with its secrets |
| `tl_spacemate_webhook` | a receiver of events |

A complete example is in
[`examples/terraform`](https://github.com/aurimasniekis/go-spacemate/tree/main/examples/terraform).

## Good to know

- Secrets go in `secrets_wo`, which Terraform does not store. Raise
  `secrets_version` to send them again.
- What somebody changes in the interface appears as a difference in the next
  plan.
- An update of SpaceMate that adds settings makes the next plan show a
  difference for that section, once. Applying it changes nothing else. So it is
  with contract 1.1.0 for `assistant`, which got the limits of
  [questions](inquiry-role.md#limits). Whoever pins the contract's digest
  changes it together with the server.
- Destroying a space only removes the connection. SpaceMan is not touched. A
  space with tasks cannot be destroyed, so no history is lost: set
  `enabled = false`.
- Tasks, approvals and conversations are not resources.
