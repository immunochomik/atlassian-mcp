# Changelog

## 0.2.0

- Accept common Jira and Confluence tool argument aliases, including
  `issueKey` for `issue`, `issueType` for `issue_type`, and `pageId` for
  `page_id`. Reject calls that supply multiple names for the same argument.

## 0.1.0

- Split Streamable HTTP into `/mcp/jira` and `/mcp/confluence`, replacing `/mcp`. Each endpoint exposes only its product's tools. Stdio serves both configured products.
- Require a password chosen at startup for local HTTP requests and restrict API token files to mode `0600` or stricter.
- Add Jira issue creation defaults by project and issue type, and validate grouping and quotes in Confluence search filters.
- Report the version at startup and via `-version`, and log periodic request and tool-call counts.

## 0.0.1

- Added Jira Cloud tools for creating, reading, searching, and updating issues, adding comments, and applying workflow transitions.
- Added Confluence Cloud tools for creating, reading, searching, and updating pages, adding and listing comments, and looking up spaces.
- Added stdio and local Streamable HTTP transports, plus support for loading Atlassian API tokens from environment variables or files.
- Added a scoped-token configuration example and documented how to find the Cloud ID.
