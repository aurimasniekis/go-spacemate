# A space, its member and its Slack channel. The provider block is on the page
# Settings, Terraform of your SpaceMate.

variable "spaceman_read_token" {
  type      = string
  sensitive = true
}

variable "spaceman_inbox_token" {
  type      = string
  sensitive = true
}

# Optional: lets the assistant ask a project's space. See the page
# "SpaceMan integration" for the grant it needs.
# variable "spaceman_inquiry_token" {
#   type      = string
#   sensitive = true
# }

resource "tl_spacemate_settings" "spaceman" {
  section = "spaceman"
  values  = jsonencode({ url = "https://spaceman.example.com" })
  secrets_wo = {
    read_token  = var.spaceman_read_token
    inbox_token = var.spaceman_inbox_token
    # inquiry_token = var.spaceman_inquiry_token
  }
  secrets_version = 1
}

resource "tl_spacemate_space" "orbit" {
  spaceman_space_id = "spc_01m9d27ymwed59kcc8p0yftccw"
  slug              = "orbit"
  name              = "Orbit"
  task_prefix       = "ORB"
  participation     = "members_only"
  inquiry_access    = "documentation"
  knowledge = [
    { role = "lead", pattern = "README.md", level = "project_summary" },
    { role = "lead", pattern = "docs/*.md", level = "documentation" },
  ]
  notify_on = ["question", "approved", "rejected", "completed"]

  depends_on = [tl_spacemate_settings.spaceman]
}

resource "tl_spacemate_space_member" "reviewer" {
  space_id = tl_spacemate_space.orbit.id
  user_id  = "usr_01m9d27ymwed59kcc8p0yftccw"
  role     = "manager"
}

resource "tl_spacemate_channel" "orbit_dev" {
  platform       = "slack"
  installation   = "T0123ABCD"
  channel_id     = "C0456EFGH"
  space_id       = tl_spacemate_space.orbit.id
  inquiry_access = "project_summary"
}
