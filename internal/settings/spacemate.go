package settings

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/aurimasniekis/go-x/apperr"
)

// SpaceManValues are the connection to SpaceMan. It is the connection named
// "primary": spaces name their connection, so more can be added later.
type SpaceManValues struct {
	URL string `json:"url" maxLength:"2000" doc:"Where SpaceMan is, such as https://spaceman.example.com"`
	// Three tokens, so that what answers questions can never file work, and what
	// reads can never ask.
	ReadToken       string `json:"read_token,omitempty" writeOnly:"true" maxLength:"500" doc:"API token for discovery and knowledge: a viewer grant narrowed to space:read and memory:read; leave out to keep the stored one"`
	ClearReadToken  bool   `json:"clear_read_token,omitempty" writeOnly:"true"`
	HasReadToken    bool   `json:"has_read_token" required:"false" readOnly:"true"`
	InboxToken      string `json:"inbox_token,omitempty" writeOnly:"true" maxLength:"500" doc:"API token for approved tasks: an operator grant narrowed to inbox:write, inbox:read_own, queue:read_own, attachment:write and attachment:read_own; leave out to keep the stored one"`
	ClearInboxToken bool   `json:"clear_inbox_token,omitempty" writeOnly:"true"`
	HasInboxToken   bool   `json:"has_inbox_token" required:"false" readOnly:"true"`

	InquiryToken      string `json:"inquiry_token,omitempty" writeOnly:"true" maxLength:"500" doc:"API token for questions to a project's space: an operator grant narrowed to inquiry:ask and inquiry:read_own. Without one the assistant cannot ask. Leave out to keep the stored one"`
	ClearInquiryToken bool   `json:"clear_inquiry_token,omitempty" writeOnly:"true"`
	HasInquiryToken   bool   `json:"has_inquiry_token" required:"false" readOnly:"true"`

	// SpaceMan does not tell its limit.
	MaxFileMB int `json:"max_file_mb" required:"false" minimum:"0" maximum:"1024" doc:"The largest file SpaceMan takes, its http.max_upload_bytes; 0: its default of 25 MB. A task with a larger file is not sent before somebody decides"`
}

const spaceManFileMB = 25

// SpaceMan is the section of SpaceManValues.
//
//nolint:gochecknoglobals // read-only definition
var SpaceMan = Define("spaceman", "SpaceMan", func() SpaceManValues { return SpaceManValues{MaxFileMB: spaceManFileMB} },
	func(s *SpaceManValues, v *apperr.Validation) {
		if s.MaxFileMB == 0 {
			s.MaxFileMB = spaceManFileMB
		}
		v.Check(s.MaxFileMB > 0 && s.MaxFileMB <= 1024, "max_file_mb", "must be 1 to 1024")
		s.URL = strings.TrimRight(strings.TrimSpace(s.URL), "/")
		if s.URL != "" {
			u, err := url.Parse(s.URL)
			v.Check(err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "",
				"url", "must be an origin such as https://spaceman.example.com")
		}
		s.ReadToken, s.InboxToken, s.InquiryToken = strings.TrimSpace(s.ReadToken), strings.TrimSpace(s.InboxToken), strings.TrimSpace(s.InquiryToken)
		v.Check(s.ReadToken == "" || s.ReadToken != s.InboxToken, "inbox_token", "must be another token than the one for reading")
		v.Check(s.InquiryToken == "" || s.InquiryToken != s.ReadToken && s.InquiryToken != s.InboxToken, "inquiry_token", "must be another token than the two others")
	},
	func(s *SpaceManValues) []Secret {
		return []Secret{{"read_token", &s.ReadToken, &s.ClearReadToken, &s.HasReadToken}, {"inbox_token", &s.InboxToken, &s.ClearInboxToken, &s.HasInboxToken},
			{"inquiry_token", &s.InquiryToken, &s.ClearInquiryToken, &s.HasInquiryToken}}
	})

// Ways the assistant signs in to Claude.
const (
	ClaudeAPIKey = "api_key"
	ClaudeOAuth  = "oauth_token"
	ClaudeHost   = "host_login"
)

// AssistantValues configure the conversational runtime.
type AssistantValues struct {
	Enabled bool   `json:"enabled" doc:"Answer questions with Claude Code. Boards work without it."`
	Binary  string `json:"binary" maxLength:"500" doc:"The claude program; empty: from PATH"`
	Auth    string `json:"auth" enum:"api_key,oauth_token,host_login" doc:"api_key and oauth_token use the stored credential in a configuration of their own; host_login uses the sign-in and plugins of the user the server runs as, and is meant for trying it out"`
	Model   string `json:"model" maxLength:"100" doc:"Model name or alias; empty: Claude Code's default"`

	Credential      string `json:"credential,omitempty" writeOnly:"true" maxLength:"2000" doc:"API key, or the token of claude setup-token; leave out to keep the stored one"`
	ClearCredential bool   `json:"clear_credential,omitempty" writeOnly:"true"`
	HasCredential   bool   `json:"has_credential" required:"false" readOnly:"true"`

	SystemPrompt       string  `json:"system_prompt" maxLength:"20000" doc:"Added to the built-in instructions, for all spaces"`
	TimeoutSeconds     int     `json:"timeout_seconds" minimum:"10" maximum:"1800"`
	MaxTurns           int     `json:"max_turns" minimum:"1" maximum:"100"`
	MaxCostUSD         float64 `json:"max_cost_usd" minimum:"0" maximum:"100" doc:"Per request; 0: no limit"`
	Concurrency        int     `json:"concurrency" minimum:"1" maximum:"32" doc:"Requests answered at the same time"`
	MaxContextChars    int     `json:"max_context_chars" minimum:"4000" maximum:"2000000" doc:"How much of a discussion is given word by word; older parts are summarized"`
	MaxAnswerChars     int     `json:"max_answer_chars" minimum:"200" maximum:"100000"`
	PersonHourlyLimit  int     `json:"person_hourly_limit" minimum:"0" maximum:"10000" doc:"Requests of one person in an hour; 0: no limit"`
	SpaceHourlyLimit   int     `json:"space_hourly_limit" minimum:"0" maximum:"100000" doc:"Requests for one space in an hour; 0: no limit"`
	SummarizeLongTalks bool    `json:"summarize_long_talks" doc:"Off: a discussion that is too long is cut, and the assistant is told so"`

	// Questions to a project's space. A pointer tells a client from before these
	// fields, which leaves them out, from one that wants no limit.
	QuestionPersonLimit  *int  `json:"question_person_limit" required:"false" minimum:"0" maximum:"1000" doc:"Questions of one person to projects' spaces in an hour; 0: no limit. Left out: 3"`
	QuestionChannelLimit *int  `json:"question_channel_limit" required:"false" minimum:"0" maximum:"1000" doc:"Questions from one channel in an hour; 0: no limit. Left out: 5"`
	QuestionTotalLimit   *int  `json:"question_total_limit" required:"false" minimum:"0" maximum:"1000" doc:"All questions in an hour, to all spaces together, as SpaceMan counts them for the token; 0: no limit. Left out: 10"`
	QuestionApproval     *bool `json:"question_approval" required:"false" doc:"Let a member of the space allow the question of somebody else in an open channel, with a reaction. Off, or where reactions are not heard: only members ask. Left out: on"`
	// QuestionEmoji is the reaction itself and not a platform's name for it.
	QuestionEmoji string `json:"question_emoji" required:"false" maxLength:"64" doc:"The reaction that allows a question, as the emoji itself; empty: ✅. Telegram does not allow every emoji, ✅ is one it does not: 👍 counts there then. Slack uses ✅ for an emoji whose name is not known. The message that asks for the reaction names the one that counts"`
}

// The defaults of the questions to a project's space. Ten in an hour is what
// SpaceMan takes from one token.
const (
	questionsOfPerson  = 3
	questionsOfChannel = 5
	questionsOfAll     = 10
	questionEmoji      = "✅"
)

// Assistant is the section of AssistantValues.
//
//nolint:gochecknoglobals // read-only definition
var Assistant = Define("assistant", "Assistant", func() AssistantValues {
	return AssistantValues{Auth: ClaudeOAuth, TimeoutSeconds: 120, MaxTurns: 15, MaxCostUSD: 0.5, Concurrency: 4, MaxContextChars: 60_000,
		MaxAnswerChars: 12_000, PersonHourlyLimit: 30, SpaceHourlyLimit: 200, SummarizeLongTalks: true,
		QuestionPersonLimit: new(questionsOfPerson), QuestionChannelLimit: new(questionsOfChannel), QuestionTotalLimit: new(questionsOfAll),
		QuestionApproval: new(true), QuestionEmoji: questionEmoji}
}, func(s *AssistantValues, v *apperr.Validation) {
	if s.QuestionPersonLimit == nil {
		s.QuestionPersonLimit = new(questionsOfPerson)
	}
	if s.QuestionChannelLimit == nil {
		s.QuestionChannelLimit = new(questionsOfChannel)
	}
	if s.QuestionTotalLimit == nil {
		s.QuestionTotalLimit = new(questionsOfAll)
	}
	if s.QuestionApproval == nil {
		s.QuestionApproval = new(true)
	}
	if s.QuestionEmoji = strings.TrimSpace(s.QuestionEmoji); s.QuestionEmoji == "" {
		s.QuestionEmoji = questionEmoji
	}
	v.Check(len(s.QuestionEmoji) <= 64 && !strings.ContainsAny(s.QuestionEmoji, " \t\r\n`*_<>[]()"), "question_emoji", "must be one emoji")
	s.Binary, s.Model, s.Credential = strings.TrimSpace(s.Binary), strings.TrimSpace(s.Model), strings.TrimSpace(s.Credential)
	v.Check(s.Auth == ClaudeAPIKey || s.Auth == ClaudeOAuth || s.Auth == ClaudeHost, "auth", "must be api_key, oauth_token or host_login")
	between := func(ok bool, field string) { v.Check(ok, field, "is outside the allowed range") }
	between(s.TimeoutSeconds >= 10 && s.TimeoutSeconds <= 1800, "timeout_seconds")
	between(s.MaxTurns >= 1 && s.MaxTurns <= 100, "max_turns")
	between(s.MaxCostUSD >= 0 && s.MaxCostUSD <= 100, "max_cost_usd")
	between(s.Concurrency >= 1 && s.Concurrency <= 32, "concurrency")
	between(s.MaxContextChars >= 4000 && s.MaxContextChars <= 2_000_000, "max_context_chars")
	between(s.MaxAnswerChars >= 200 && s.MaxAnswerChars <= 100_000, "max_answer_chars")
	between(s.PersonHourlyLimit >= 0, "person_hourly_limit")
	between(s.SpaceHourlyLimit >= 0, "space_hourly_limit")
	between(*s.QuestionPersonLimit >= 0 && *s.QuestionPersonLimit <= 1000, "question_person_limit")
	between(*s.QuestionChannelLimit >= 0 && *s.QuestionChannelLimit <= 1000, "question_channel_limit")
	between(*s.QuestionTotalLimit >= 0 && *s.QuestionTotalLimit <= 1000, "question_total_limit")
}, func(s *AssistantValues) []Secret {
	return []Secret{{"credential", &s.Credential, &s.ClearCredential, &s.HasCredential}}
})

// SlackValues are the connection to a Slack workspace, over Socket Mode.
type SlackValues struct {
	Enabled    bool `json:"enabled"`
	MatchEmail bool `json:"match_email" required:"false" doc:"Link people to the account with the e-mail address Slack has confirmed for them, without a code. Needs the scope users:read.email."`

	BotToken      string `json:"bot_token,omitempty" writeOnly:"true" maxLength:"500" doc:"Bot user OAuth token, xoxb-…; leave out to keep the stored one"`
	ClearBotToken bool   `json:"clear_bot_token,omitempty" writeOnly:"true"`
	HasBotToken   bool   `json:"has_bot_token" required:"false" readOnly:"true"`
	AppToken      string `json:"app_token,omitempty" writeOnly:"true" maxLength:"500" doc:"App-level token with connections:write, xapp-…; leave out to keep the stored one"`
	ClearAppToken bool   `json:"clear_app_token,omitempty" writeOnly:"true"`
	HasAppToken   bool   `json:"has_app_token" required:"false" readOnly:"true"`
}

// Slack is the section of SlackValues.
//
//nolint:gochecknoglobals // read-only definition
var Slack = Define("slack", "Slack", func() SlackValues { return SlackValues{} },
	func(s *SlackValues, v *apperr.Validation) {
		s.BotToken, s.AppToken = strings.TrimSpace(s.BotToken), strings.TrimSpace(s.AppToken)
		v.Check(s.BotToken == "" || strings.HasPrefix(s.BotToken, "xoxb-"), "bot_token", "must start with xoxb-")
		v.Check(s.AppToken == "" || strings.HasPrefix(s.AppToken, "xapp-"), "app_token", "must start with xapp-")
	},
	func(s *SlackValues) []Secret {
		return []Secret{{"bot_token", &s.BotToken, &s.ClearBotToken, &s.HasBotToken}, {"app_token", &s.AppToken, &s.ClearAppToken, &s.HasAppToken}}
	})

// TelegramValues are the connection to a Telegram bot, by long polling.
type TelegramValues struct {
	Enabled bool `json:"enabled"`

	Token      string `json:"token,omitempty" writeOnly:"true" maxLength:"200" doc:"Token from @BotFather; leave out to keep the stored one"`
	ClearToken bool   `json:"clear_token,omitempty" writeOnly:"true"`
	HasToken   bool   `json:"has_token" required:"false" readOnly:"true"`
}

var telegramToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]{20,}$`)

// Telegram is the section of TelegramValues.
//
//nolint:gochecknoglobals // read-only definition
var Telegram = Define("telegram", "Telegram", func() TelegramValues { return TelegramValues{} },
	func(s *TelegramValues, v *apperr.Validation) {
		s.Token = strings.TrimSpace(s.Token)
		v.Check(s.Token == "" || telegramToken.MatchString(s.Token), "token", "is not a bot token of @BotFather")
	},
	func(s *TelegramValues) []Secret {
		return []Secret{{"token", &s.Token, &s.ClearToken, &s.HasToken}}
	})

// DiscordValues are the connection to a Discord bot, over the gateway.
type DiscordValues struct {
	Enabled bool `json:"enabled"`

	Token      string `json:"token,omitempty" writeOnly:"true" maxLength:"200" doc:"Token of the bot, from the page Bot of Discord's developer portal; leave out to keep the stored one"`
	ClearToken bool   `json:"clear_token,omitempty" writeOnly:"true"`
	HasToken   bool   `json:"has_token" required:"false" readOnly:"true"`
}

var discordToken = regexp.MustCompile(`^[\w-]{18,}\.[\w-]{5,}\.[\w-]{20,}$`)

// Discord is the section of DiscordValues.
//
//nolint:gochecknoglobals // read-only definition
var Discord = Define("discord", "Discord", func() DiscordValues { return DiscordValues{} },
	func(s *DiscordValues, v *apperr.Validation) {
		s.Token = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s.Token), "Bot "))
		v.Check(s.Token == "" || discordToken.MatchString(s.Token), "token", "is not a bot token; it has three parts with dots between them")
	},
	func(s *DiscordValues) []Secret {
		return []Secret{{"token", &s.Token, &s.ClearToken, &s.HasToken}}
	})
