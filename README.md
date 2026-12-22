# Atlassian MCP

A Go MCP server that wraps Jira Cloud and Confluence Cloud REST APIs. Configure
credentials for either product or both. The server reads tokens from the
environment or a file, and each tool operates with the permissions of its
configured account.

## Setup

Requires Go 1.27.5 or newer.

```sh
make build
mkdir -p ~/.config/atlassian-mcp
cp config.example.yaml ~/.config/atlassian-mcp/config.yaml
```

### Atlassian API tokens

Sign in to your [Atlassian account's API tokens page](https://id.atlassian.com/manage-profile/security/api-tokens).
Select **Create API token** or **Create API token with scopes**, give it a name,
and set an expiration date. For a scoped token, select Jira or Confluence and
the scopes needed for the tools you plan to use. Copy the token when it is
created and store it securely.

The example config uses scoped-token gateway URLs. Replace `<cloud-id>` in
each `url` with the value from your Atlassian site and set `email` for each
product. Set the environment
variable named by `token_env` in the environment that launches the server,
or replace `token_env` with `token_file` pointing to a file containing only the
token. Use a private token file (mode 0600). To share one token across both
products, point both entries at the same environment variable or file. Omit
an entire product section to disable its tools.

If you selected **Create API token with scopes**, use the gateway URLs below.
Find your site's Cloud ID by opening
`https://<your-site>.atlassian.net/_edge/tenant_info` and copying the `cloudId`
value. Keep `email` set to the Atlassian account that created the token.
For a service account using a bearer token, omit `email` and use a gateway URL.

| Product | Scoped token base URL |
| --- | --- |
| Jira | `https://api.atlassian.com/ex/jira/<cloud-id>` |
| Confluence | `https://api.atlassian.com/ex/confluence/<cloud-id>` |

For tokens created without scopes, use the site URL
`https://<your-site>.atlassian.net`. The wrapper appends `/rest/api/3` for Jira
and the `/wiki` API paths for Confluence. Restart the server after changing
the config.

### Jira create defaults

Some projects require custom fields on create. Under `jira.defaults`, set
values per project key and issue type (name or ID). `jira_create_issue` fills
them in when the caller does not set them, and lists them in its tool
description. Use option IDs (`{id: "12522"}`), which you can find in
`/rest/api/3/issue/createmeta/<project>/issuetypes/<type-id>`. See
`config.example.yaml`.

See [Atlassian account tokens](https://support.atlassian.com/atlassian-account/docs/manage-api-tokens-for-your-atlassian-account/)
[service account tokens](https://support.atlassian.com/user-management/docs/manage-api-tokens-for-service-accounts/),
and [how to find your Cloud ID](https://support.atlassian.com/jira/kb/retrieve-my-atlassian-sites-cloud-id/).

### stdio

Register the binary with your MCP client. For clients that use an
`mcpServers` JSON object, use an entry like this.

```json
{
  "mcpServers": {
    "atlassian": {
      "command": "/absolute/path/to/atlassian-mcp",
      "args": ["-config", "/absolute/path/to/config.yaml"]
    }
  }
}
```

With a token file, the client only needs the config path in its command.
The default config is `~/.config/atlassian-mcp/config.yaml`.

### Streamable HTTP

Start the server in a terminal.

```sh
./atlassian-mcp -transport http
```

Before opening the loopback listener, the server prompts you to choose an MCP
password with terminal echo disabled. Choose a long password using letters,
digits, or `._~+/-`. This is separate from the Atlassian API tokens. The server
keeps a salted Argon2id verifier for the current process. Restart the server to
choose a new password.

Point your local MCP client at one of these endpoints and send the original
password in `Authorization: Bearer <password>` on every request.

| Endpoint | Tools |
| --- | --- |
| `http://127.0.0.1:8788/mcp/jira` | Jira only |
| `http://127.0.0.1:8788/mcp/confluence` | Confluence only |

Register Jira and Confluence as separate MCP servers so a client only loads the
tool list it needs.

#### Pi coding agent

Register the endpoint once. Pi saves the environment variable reference in its
MCP config. [Pi MCP documentation](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/mcp.md#quick-setup)

```sh
pi mcp add jira \
  --url http://127.0.0.1:8788/mcp/jira \
  --bearer-token-env-var ATLASSIAN_MCP_TOKEN
pi mcp add confluence \
  --url http://127.0.0.1:8788/mcp/confluence \
  --bearer-token-env-var ATLASSIAN_MCP_TOKEN
```

After starting the server, run this in a separate zsh terminal and enter the
same password. Relaunch Pi after changing the server password.

```zsh
(
  read -rs 'ATLASSIAN_MCP_TOKEN?Atlassian MCP password: ' || exit 1
  printf '\n'
  export ATLASSIAN_MCP_TOKEN
  pi
)
```

### Version and request logs

Both transports log the server version at startup. Run `./atlassian-mcp -version`
to print it without loading a config.

Every minute, the server logs MCP request and tool-call counts for the
interval and since startup. Tool calls are included in the request count.
To change the interval, pass a duration such as `-stats-interval 30s` or
`-stats-interval 5m`. Set `-stats-interval 0` to turn off periodic logs.
Startup and counter logs go to stderr.

## Tools

| Jira | Confluence |
| --- | --- |
| `jira_create_issue` | `confluence_create_page` |
| `jira_get_issue` | `confluence_get_page` |
| `jira_search_issues` | `confluence_search_pages` |
| `jira_update_issue` | `confluence_update_page` |
| `jira_add_comment` | `confluence_add_comment` |
| `jira_list_transitions` | `confluence_list_comments` |
| `jira_transition_issue` | `confluence_list_spaces` |

Use the argument names in `tools/list`. The server also accepts common aliases,
such as `issueKey` or `issue_key` for `issue`, `projectKey` for `project`,
`issueType` for `issue_type`, and `pageId` for `page_id`. Supply only one name
per argument.

**Jira.** Create with `{"project":"ENG","issue_type":"Task","summary":"Update onboarding"}`.
Use `fields` on create or update for Jira fields such as `labels`,
`assignee: {"accountId":"..."}`, or project-specific required fields.
Descriptions and comments accept plain text, which the server converts to
Atlassian Document Format. Search with `{"jql":"project = ENG ORDER BY updated DESC"}`
and pass the response's `nextPageToken` as `next_page_token` to continue.
For status changes, list the available transitions and pass the chosen
`transition_id` to `jira_transition_issue`. See the [Jira Cloud REST API](https://developer.atlassian.com/cloud/jira/platform/rest/v3/).

**Confluence.** Resolve a space key with `confluence_list_spaces`, then create
with `{"space_id":"123","title":"Onboarding","body":"<p>Welcome</p>"}`.
Pages use Confluence storage markup in `body`. To edit a page, read it and
send its `version.number` as `version`, along with the new title, full
replacement body, or both. If the edit conflicts, read the page again and
reconcile the changes. Comments accept plain text. Search with a CQL filter
such as `{"cql":"space = ENG AND title ~ onboarding"}`. Pass the response's
`next_cursor` as `cursor` on the next call with the same filters. See
[Confluence page operations](https://developer.atlassian.com/cloud/confluence/rest/v2/api-group-page/)
and [CQL search](https://developer.atlassian.com/cloud/confluence/rest/v1/api-group-search/).
