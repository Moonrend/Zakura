// GENERATED FILE - DO NOT EDIT.
// Snapshot of Moonrend/acp-registry dist/index.json.
// Refresh with: pnpm acp:sync-registry
import type { AcpCuratedIndex } from "./acp-registry-client.js";

export const ACP_REGISTRY_SNAPSHOT = {
  "schemaVersion": 1,
  "imagePrefix": "ghcr.io/moonrend/acp-registry",
  "agents": [
    {
      "id": "amp-acp",
      "name": "Amp",
      "version": "0.14.0",
      "profileId": "amp",
      "image": "ghcr.io/moonrend/acp-registry/amp-acp:0.14.0",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "需先由管理员准备包含 Amp CLI 的镜像",
              "填写 Amp 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "需先由管理员准备包含 Amp CLI 的镜像",
              "使用 Amp 账号，在终端完成授权",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认当前团队已开通 Amp，再重新连接"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "AMP_API_KEY"
        ]
      },
      "homepage": "https://github.com/tao12345666333/amp-acp",
      "integration": {
        "installHint": "该适配器依赖 Amp CLI，当前镜像未包含该程序。"
      }
    },
    {
      "id": "antigravity-acp",
      "name": "Google Antigravity",
      "version": "1.6.2",
      "profileId": "antigravity-acp",
      "image": "ghcr.io/moonrend/acp-registry/antigravity-acp:1.6.2",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Antigravity CLI 中选择 Google 账号",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认账号有 Antigravity 访问权，再重新授权"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://antigravity.google/docs/ide/extensions"
    },
    {
      "id": "auggie",
      "name": "Auggie CLI",
      "version": "1.3.1",
      "profileId": "auggie",
      "image": "ghcr.io/moonrend/acp-registry/auggie:1.3.1",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "用组织的 Augment 账号登录 Auggie",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查组织域名和席位，重新发起登录"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/augmentcode/auggie"
    },
    {
      "id": "autohand",
      "name": "Autohand Code",
      "version": "0.9.16",
      "profileId": "autohand",
      "image": "ghcr.io/moonrend/acp-registry/autohand:0.9.16",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "先在 Autohand CLI 配置模型提供商",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查提供商与模型是否匹配，再重试"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/autohandai/code-cli"
    },
    {
      "id": "bob",
      "name": "Bob",
      "version": "2.2.0",
      "profileId": "bob",
      "image": "ghcr.io/moonrend/acp-registry/bob:2.2.0",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 IBM Bob API Key",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "组织单点登录",
            "steps": [
              "使用 IBM Bob 账号完成企业登录",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认 IBM 组织和产品授权，重新连接"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "BOB_API_KEY"
        ]
      },
      "homepage": "https://bob.ibm.com"
    },
    {
      "id": "claude-acp",
      "name": "Claude Code",
      "version": "0.75.1",
      "profileId": "claude-code",
      "image": "ghcr.io/moonrend/acp-registry/claude-acp:0.75.1",
      "ui": {
        "primary": "oauth",
        "flows": [
          {
            "mode": "oauth",
            "action": "token",
            "label": "订阅令牌",
            "steps": [
              "在自己的终端运行 claude setup-token，将结果填入下方",
              "返回后在新会话确认账号"
            ],
            "fields": [
              "oauth_token"
            ]
          },
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 Anthropic 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key",
              "base_url",
              "model"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "已有配置",
            "steps": [
              "确认此代理在当前登录目录中已完成配置",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "令牌被拒时检查订阅授权，或切换至 Anthropic API Key"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}",
          "CLAUDE_CONFIG_DIR": "${STATE_DIR}"
        },
        "artifacts": [
          {
            "durable": ".claude/.credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          },
          {
            "durable": ".claude/settings.json",
            "runtime": "settings.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          },
          {
            "durable": ".claude/settings.local.json",
            "runtime": "settings.local.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          },
          {
            "durable": ".claude/CLAUDE.md",
            "runtime": "CLAUDE.md",
            "sync": "exit",
            "when": [
              "self"
            ]
          },
          {
            "durable": ".claude.json",
            "runtime": ".claude.json",
            "sync": "none",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "account": {
          "login": "claude-token",
          "credential": ".claude/.credentials.json",
          "identity": "profile",
          "history": [
            ".claude/projects"
          ]
        },
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "apiKeyEnv": [
          "ANTHROPIC_API_KEY"
        ]
      },
      "homepage": "https://github.com/agentclientprotocol/claude-agent-acp",
      "integration": {
        "sessionModeId": "default"
      }
    },
    {
      "id": "cline",
      "name": "Cline",
      "version": "3.0.77",
      "profileId": "cline",
      "image": "ghcr.io/moonrend/acp-registry/cline:3.0.77",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Cline 中选择提供商并完成授权",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查 Cline 的提供商设置和模型权限"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/cline/cline"
    },
    {
      "id": "codebuddy-code",
      "name": "Codebuddy Code",
      "version": "2.192.0",
      "profileId": "codebuddy",
      "image": "ghcr.io/moonrend/acp-registry/codebuddy-code:2.192.0",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 CodeBuddy CLI 中选择账号所属区域并登录",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查腾讯账号的团队席位与服务区域"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://www.codebuddy.cn/cli/"
    },
    {
      "id": "codex-acp",
      "name": "Codex",
      "version": "2.18.0",
      "profileId": "codex",
      "image": "ghcr.io/moonrend/acp-registry/codex-acp:2.18.0",
      "ui": {
        "primary": "oauth",
        "flows": [
          {
            "mode": "oauth",
            "action": "device",
            "label": "设备码",
            "steps": [
              "获取设备码，在 OpenAI 授权页确认账号",
              "返回后在新会话确认账号"
            ],
            "fields": []
          },
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 OpenAI 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key",
              "base_url",
              "model"
            ]
          },
          {
            "mode": "route",
            "action": "route",
            "label": "Zakura 路由",
            "steps": [
              "沿用空间的模型授权，无需填写个人密钥",
              "在新会话选择空间已授权的模型"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "已有配置",
            "steps": [
              "确认此代理在当前登录目录中已完成配置",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "设备码过期请重新获取，文件冲突请改选独立登录目录"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}",
          "CODEX_HOME": "${STATE_DIR}",
          "CODEX_SQLITE_HOME": "${STATE_DIR}"
        },
        "artifacts": [
          {
            "durable": ".codex/auth.json",
            "runtime": "auth.json",
            "sync": "codex_auth",
            "when": [
              "self",
              "oauth"
            ]
          },
          {
            "durable": ".codex/auth.json",
            "runtime": "auth.json",
            "sync": "none",
            "when": [
              "api_key"
            ]
          },
          {
            "durable": ".codex/config.toml",
            "runtime": "config.toml",
            "sync": "exit",
            "when": [
              "self"
            ]
          },
          {
            "durable": ".codex/config.toml",
            "runtime": "config.toml",
            "sync": "none",
            "when": [
              "oauth",
              "api_key"
            ]
          }
        ]
      },
      "auth": {
        "account": {
          "login": "codex-device",
          "credential": ".codex/auth.json",
          "identity": "id-token",
          "history": [
            ".codex/sessions",
            ".codex/archived_sessions"
          ]
        },
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "apiKeyEnv": [
          "OPENAI_API_KEY",
          "CODEX_API_KEY"
        ],
        "noBrowserEnv": {
          "NO_BROWSER": "1"
        }
      },
      "homepage": "https://github.com/agentclientprotocol/codex-acp",
      "integration": {
        "zakuraRoute": true
      }
    },
    {
      "id": "cortex-code",
      "name": "Cortex Code",
      "version": "1.0.73",
      "profileId": "cortex-code",
      "image": "ghcr.io/moonrend/acp-registry/cortex-code:1.0.73",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "用 Snowflake 连接配置登录 Cortex Code",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查账户标识、角色和仓库访问权"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://docs.snowflake.com/en/user-guide/cortex-code/cortex-code"
    },
    {
      "id": "corust-agent",
      "name": "Corust Agent",
      "version": "0.6.0",
      "profileId": "corust-agent",
      "image": "ghcr.io/moonrend/acp-registry/corust-agent:0.6.0",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "按 Corust 提示配置账号与工作区",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查 Corust 服务权限，重新建立会话"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/Corust-ai/corust-agent-release"
    },
    {
      "id": "crow-cli",
      "name": "crow-cli",
      "version": "0.1.56",
      "profileId": "crow-cli",
      "image": "ghcr.io/moonrend/acp-registry/crow-cli:0.1.56",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 crow-cli 中选择模型来源",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认所选提供商有权使用该模型"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/crow-cli/crow-cli"
    },
    {
      "id": "cursor",
      "name": "Cursor",
      "version": "2026.12.23",
      "profileId": "cursor",
      "image": "ghcr.io/moonrend/acp-registry/cursor:2026.12.23",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Cursor CLI 中完成浏览器登录",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认浏览器登录的是有 CLI 权限的账号"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://cursor.com/docs/cli/acp"
    },
    {
      "id": "deepagents",
      "name": "DeepAgents",
      "version": "0.1.48",
      "profileId": "deepagents",
      "image": "ghcr.io/moonrend/acp-registry/deepagents:0.1.48",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 Anthropic API Key",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "配置 DeepAgents 所需的模型提供商",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "启动失败请检查适配器依赖和提供商配置"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "ANTHROPIC_API_KEY"
        ]
      },
      "homepage": "https://github.com/langchain-ai/deepagentsjs"
    },
    {
      "id": "devin",
      "name": "Devin",
      "version": "3000.18.13",
      "profileId": "devin",
      "image": "ghcr.io/moonrend/acp-registry/devin:3000.18.13",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 Devin 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "使用有 Devin CLI 权限的组织账号登录",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查 Devin 团队授权和组织选择"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "DEVIN_API_KEY"
        ]
      },
      "homepage": "https://github.com/CognitionAI/devin-cli"
    },
    {
      "id": "dimcode",
      "name": "DimCode",
      "version": "0.5.50",
      "profileId": "dimcode",
      "image": "ghcr.io/moonrend/acp-registry/dimcode:0.5.50",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 DimCode 中选择服务并登录",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "重新检查 DimCode 的账号和模型来源"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://dimagent.cn/"
    },
    {
      "id": "dirac",
      "name": "Dirac",
      "version": "0.6.9",
      "profileId": "dirac",
      "image": "ghcr.io/moonrend/acp-registry/dirac:0.6.9",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 Dirac 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "route",
            "action": "route",
            "label": "Zakura 路由",
            "steps": [
              "沿用空间的模型授权，无需填写个人密钥",
              "在新会话选择空间已授权的模型"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Dirac 中选择原生提供商",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "网关失败请检查模型名称与兼容端点"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "DIRAC_API_KEY"
        ]
      },
      "homepage": "https://github.com/dirac-run/dirac",
      "integration": {
        "zakuraRoute": true,
        "env": {
          "DIRAC_PROVIDER": "openai",
          "DIRAC_API_KEY": "${managed.zakura_api_key}",
          "DIRAC_BASE_URL": "${managed.zakura_base_url}",
          "DIRAC_MODEL": "${managed.model}"
        }
      }
    },
    {
      "id": "dsh",
      "name": "DeepSeek Harness（预览）",
      "version": "0.4.0-rc.1",
      "profileId": "dsh",
      "image": "ghcr.io/moonrend/acp-registry/dsh:0.4.0-rc.1",
      "lifecycle": "preview",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 DeepSeek Harness 配置提供商，再使用 ACP 配置启动",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "预览版的配置格式可能变化，请核对版本和模型路由"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "home"
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/deepseek-ai/deepseek-harness"
    },
    {
      "id": "factory-droid",
      "name": "Factory Droid",
      "version": "1.42.0",
      "profileId": "factory-droid",
      "image": "ghcr.io/moonrend/acp-registry/factory-droid:1.42.0",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 Factory 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "使用 Factory 账号登录 Droid",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认组织允许 Droid CLI，再重试授权"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "FACTORY_API_KEY"
        ]
      },
      "homepage": "https://factory.ai/product/cli"
    },
    {
      "id": "fast-agent",
      "name": "fast-agent",
      "version": "0.11.7",
      "profileId": "fast-agent",
      "image": "ghcr.io/moonrend/acp-registry/fast-agent:0.11.7",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 OpenAI 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key",
              "base_url",
              "model"
            ]
          },
          {
            "mode": "route",
            "action": "route",
            "label": "Zakura 路由",
            "steps": [
              "沿用空间的模型授权，无需填写个人密钥",
              "在新会话选择空间已授权的模型"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "检查 fast-agent 的模型与提供商配置",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "启动失败请检查 fast-agent-mcp 的 ACP 入口"
      },
      "dist": {
        "kind": "uvx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "OPENAI__API_KEY"
        ]
      },
      "homepage": "https://github.com/evalstate/fast-agent",
      "integration": {
        "zakuraRoute": true,
        "env": {
          "FAST_AGENT_MODEL": "generic.${managed.model}",
          "GENERIC__API_KEY": "${managed.zakura_api_key}",
          "GENERIC__BASE_URL": "${managed.zakura_base_url}",
          "GENERIC__DEFAULT_MODEL": "${managed.model}"
        }
      }
    },
    {
      "id": "fx-acp",
      "name": "fx",
      "version": "0.0.21",
      "profileId": "fx",
      "image": "ghcr.io/moonrend/acp-registry/fx-acp:0.0.21",
      "ui": {
        "primary": "oauth",
        "flows": [
          {
            "mode": "oauth",
            "action": "terminal",
            "label": "Vercel 登录",
            "steps": [
              "在终端通过 fx login 完成 Vercel 授权",
              "返回后在新会话确认账号"
            ],
            "fields": []
          },
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 AI Gateway 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key",
              "base_url",
              "model"
            ]
          },
          {
            "mode": "route",
            "action": "route",
            "label": "Zakura 路由",
            "steps": [
              "沿用空间的模型授权，无需填写个人密钥",
              "在新会话选择空间已授权的模型"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "已有配置",
            "steps": [
              "确认此代理在当前登录目录中已完成配置",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "核对 AI Gateway 的团队、项目与模型权限"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${HOME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".fx",
            "runtime": ".fx",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "account": {
          "login": "fx-login"
        },
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "apiKeyEnv": [
          "AI_GATEWAY_API_KEY"
        ]
      },
      "description": "fx CLI（fx acp）— Vercel AI Gateway 驱动的编码代理",
      "homepage": "https://fx.sh",
      "integration": {
        "preinstalled": true,
        "zakuraRoute": true
      }
    },
    {
      "id": "gemini",
      "name": "Gemini CLI",
      "version": "0.74.1",
      "profileId": "gemini-cli",
      "image": "ghcr.io/moonrend/acp-registry/gemini:0.74.1",
      "ui": {
        "primary": "oauth",
        "flows": [
          {
            "mode": "oauth",
            "action": "terminal",
            "label": "Google 登录",
            "steps": [
              "在 Gemini CLI 中选择 Google 登录，在浏览器确认",
              "返回后在新会话确认账号"
            ],
            "fields": []
          },
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 Gemini 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key",
              "model"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "已有配置",
            "steps": [
              "确认此代理在当前登录目录中已完成配置",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "无法回调时回到终端查看提示，或改用 Gemini API Key"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".gemini/oauth_creds.json",
            "runtime": ".gemini/oauth_creds.json",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          },
          {
            "durable": ".gemini/google_accounts.json",
            "runtime": ".gemini/google_accounts.json",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          },
          {
            "durable": ".gemini/settings.json",
            "runtime": ".gemini/settings.json",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "account": {
          "login": "gemini",
          "credential": ".gemini/oauth_creds.json",
          "identity": "id-token",
          "history": [
            ".gemini/tmp"
          ]
        },
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "apiKeyEnv": [
          "GEMINI_API_KEY",
          "GOOGLE_API_KEY"
        ]
      },
      "homepage": "https://github.com/google-gemini/gemini-cli"
    },
    {
      "id": "github-copilot-cli",
      "name": "GitHub Copilot",
      "version": "1.0.129",
      "profileId": "copilot",
      "image": "ghcr.io/moonrend/acp-registry/github-copilot-cli:1.0.129",
      "ui": {
        "primary": "oauth",
        "flows": [
          {
            "mode": "oauth",
            "action": "terminal",
            "label": "GitHub 登录",
            "steps": [
              "打开终端给出的 GitHub 验证链接，输入设备码并授权",
              "返回后在新会话确认账号"
            ],
            "fields": []
          },
          {
            "mode": "api_key",
            "action": "key",
            "label": "GitHub PAT",
            "steps": [
              "填写 有 Copilot 权限的 GitHub PAT",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "已有配置",
            "steps": [
              "确认此代理在当前登录目录中已完成配置",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查 Copilot 席位和组织 SSO 授权"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "account": {
          "login": "copilot",
          "history": [
            ".copilot/session-state"
          ]
        },
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "apiKeyEnv": [
          "GH_TOKEN",
          "GITHUB_TOKEN"
        ]
      },
      "homepage": "https://github.com/github/copilot-cli"
    },
    {
      "id": "gitlab-duo",
      "name": "GitLab Duo",
      "version": "10.11.0",
      "profileId": "gitlab-duo",
      "image": "ghcr.io/moonrend/acp-registry/gitlab-duo:10.11.0",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "使用开通 Duo 的 GitLab 实例登录",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认实例地址与 Duo 席位，重新授权"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://gitlab.com/gitlab-org/editor-extensions/gitlab-lsp"
    },
    {
      "id": "glm-acp-agent",
      "name": "GLM Agent",
      "version": "1.21.1",
      "profileId": "glm-acp-agent",
      "image": "ghcr.io/moonrend/acp-registry/glm-acp-agent:1.21.1",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 Z.AI API Key",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "按 GLM Agent 的提示配置服务区域与密钥",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "核对 GLM 服务区域和订阅对应的端点"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "Z_AI_API_KEY"
        ]
      },
      "homepage": "https://github.com/stefandevo/glm-acp-agent"
    },
    {
      "id": "goose",
      "name": "goose",
      "version": "1.64.0",
      "profileId": "goose",
      "image": "ghcr.io/moonrend/acp-registry/goose:1.64.0",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 OpenAI 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "route",
            "action": "route",
            "label": "Zakura 路由",
            "steps": [
              "沿用空间的模型授权，无需填写个人密钥",
              "在新会话选择空间已授权的模型"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Goose 中选择提供商并配置模型",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查提供商是否已启用，确认模型名"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "OPENAI_API_KEY"
        ]
      },
      "homepage": "https://github.com/block/goose",
      "integration": {
        "zakuraRoute": true,
        "env": {
          "GOOSE_PROVIDER": "openai",
          "GOOSE_MODEL": "${managed.model}",
          "OPENAI_API_KEY": "${managed.zakura_api_key}",
          "OPENAI_HOST": "${managed.zakura_base_url}",
          "OPENAI_BASE_PATH": "chat/completions"
        }
      }
    },
    {
      "id": "grok-build",
      "name": "Grok Build",
      "version": "1.0.121",
      "profileId": "grok",
      "image": "ghcr.io/moonrend/acp-registry/grok-build:1.0.121",
      "ui": {
        "primary": "oauth",
        "flows": [
          {
            "mode": "oauth",
            "action": "terminal",
            "label": "Grok 账号",
            "steps": [
              "在 Grok 终端选择账号登录，按提示确认设备",
              "返回后在新会话确认账号"
            ],
            "fields": []
          },
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 xAI 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key",
              "model",
              "base_url"
            ]
          },
          {
            "mode": "route",
            "action": "route",
            "label": "Zakura 路由",
            "steps": [
              "沿用空间的模型授权，无需填写个人密钥",
              "在新会话选择空间已授权的模型"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "已有配置",
            "steps": [
              "确认此代理在当前登录目录中已完成配置",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "设备授权超时请取消后重试，检查 xAI 账号权限"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "account": {
          "login": "grok-device",
          "credential": ".grok/auth.json",
          "identity": "id-token",
          "history": [
            ".grok/sessions"
          ]
        },
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "apiKeyEnv": [
          "XAI_API_KEY",
          "GROK_API_KEY"
        ]
      },
      "homepage": "https://x.ai/cli",
      "integration": {
        "zakuraRoute": true
      }
    },
    {
      "id": "harn",
      "name": "Harn",
      "version": "0.10.205",
      "profileId": "harn",
      "image": "ghcr.io/moonrend/acp-registry/harn:0.10.205",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Harn 中配置当前服务与账号",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "核对 Harn 的提供商连接与服务配置"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/burin-labs/harn"
    },
    {
      "id": "hermes-acp",
      "name": "Hermes",
      "version": "0.19.0",
      "profileId": "hermes",
      "image": "ghcr.io/moonrend/acp-registry/hermes-acp:0.19.0",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 模型服务 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "provider",
              "model",
              "api_key",
              "base_url"
            ]
          },
          {
            "mode": "route",
            "action": "route",
            "label": "Zakura 路由",
            "steps": [
              "沿用空间的模型授权，无需填写个人密钥",
              "在新会话选择空间已授权的模型"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Hermes 终端配置提供商与默认模型",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查模型配置与环境变量是否指向同一提供商"
      },
      "dist": {
        "kind": "uvx"
      },
      "storage": {
        "mode": "home",
        "env": {
          "HOME": "${HOME_DIR}",
          "HERMES_HOME": "${HOME_DIR}"
        },
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          },
          {
            "durable": "home",
            "runtime": "home",
            "sync": "none",
            "when": [
              "api_key"
            ]
          }
        ]
      },
      "auth": {
        "account": {
          "login": "hermes",
          "credential": "auth.json",
          "identity": "profile"
        },
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "LLM_API_KEY",
          "OPENAI_API_KEY"
        ]
      },
      "description": "Hermes Agent（hermes-acp）— 支持 MCP 的 Python 编码代理",
      "homepage": "https://pypi.org/project/hermes-agent/",
      "integration": {
        "zakuraRoute": true,
        "dotenv": {
          ".env": "LLM_PROVIDER=${provider}\nLLM_MODEL=${model}\nLLM_API_KEY=${api_key}\nOPENAI_API_KEY=${api_key}\nHERMES_API_KEY=${api_key}\nOPENAI_API_TOKEN=${api_key}\nAPI_KEY=${api_key}\nLLM_BASE_URL=${base_url}\nOPENAI_BASE_URL=${base_url}\nOPENAI_API_BASE=${base_url}\nOPENAI_API_BASE_URL=${base_url}\nLLM_API_BASE=${base_url}\nLLM_API_BASE_URL=${base_url}\nHERMES_BASE_URL=${base_url}\n"
        },
        "runtimeFiles": {
          "config.yaml": "model:\n  provider: ${runtime_provider}\n  default: ${model}\n  base_url: ${base_url}\n  api_key: ${api_key}\n"
        }
      }
    },
    {
      "id": "junie",
      "name": "Junie",
      "version": "4327.12.0",
      "profileId": "junie",
      "image": "ghcr.io/moonrend/acp-registry/junie:4327.12.0",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 JetBrains 授权页确认 Junie 账号",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "核对 JetBrains 许可证与组织限制"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/JetBrains/junie-acp-release"
    },
    {
      "id": "kilo",
      "name": "Kilo",
      "version": "7.11.3",
      "profileId": "kilo",
      "image": "ghcr.io/moonrend/acp-registry/kilo:7.11.3",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Kilo CLI 中连接账号或提供商",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认 Kilo 的工作区和模型来源一致"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/Kilo-Org/kilocode"
    },
    {
      "id": "kimchi",
      "name": "Kimchi",
      "version": "1.70.1",
      "profileId": "kimchi",
      "image": "ghcr.io/moonrend/acp-registry/kimchi:1.70.1",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 Kimchi API Key",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "组织单点登录",
            "steps": [
              "先为 Kimchi 配置所需的模型提供商",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "分别核对参与任务的模型访问权"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "KIMCHI_API_KEY"
        ]
      },
      "homepage": "https://github.com/getkimchi/kimchi"
    },
    {
      "id": "kimi-code-v2",
      "name": "Kimi Code",
      "version": "2.11.1",
      "profileId": "kimi-code-v2",
      "image": "ghcr.io/moonrend/acp-registry/kimi-code-v2:2.11.1",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "OAuth 或密钥",
            "steps": [
              "在 Kimi Code 中输入 /login，选择 Kimi OAuth 或 Moonshot API Key",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "在新版终端重试 /login，不要复用旧版的登录目录"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/MoonshotAI/kimi-code"
    },
    {
      "id": "kimi",
      "name": "Kimi CLI（旧版）",
      "version": "1.52.0",
      "profileId": "kimi-code",
      "image": "ghcr.io/moonrend/acp-registry/kimi:1.52.0",
      "ui": {
        "primary": "oauth",
        "flows": [
          {
            "mode": "oauth",
            "action": "terminal",
            "label": "Kimi 账号",
            "steps": [
              "按 kimi login 的提示打开验证链接并完成授权",
              "返回后在新会话确认账号"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "已有配置",
            "steps": [
              "确认此代理在当前登录目录中已完成配置",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "不要混用新版 Kimi Code 的目录，必要时选择独立目录"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "account": {
          "login": "kimi",
          "credential": ".kimi/credentials/kimi-code.json",
          "identity": "profile",
          "history": [
            ".kimi/sessions"
          ]
        },
        "modes": [
          "self",
          "oauth"
        ]
      },
      "homepage": "https://github.com/MoonshotAI/kimi-cli"
    },
    {
      "id": "kiro-acp",
      "name": "Kiro CLI",
      "version": "3.14.0",
      "profileId": "kiro",
      "image": "ghcr.io/moonrend/acp-registry/kiro-acp:3.14.0",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Kiro CLI 选择登录方式，按提示确认设备码",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查 Builder ID 或组织入口，设备码过期请重新登录"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit"
          }
        ]
      },
      "auth": {
        "account": {
          "login": "kiro-login"
        },
        "modes": [
          "self"
        ]
      },
      "description": "AWS Kiro CLI（kiro-cli acp）— 支持 AGENTS.md、Skills 与 MCP",
      "homepage": "https://kiro.dev"
    },
    {
      "id": "minimax-code",
      "name": "MiniMax Code",
      "version": "0.9.3",
      "profileId": "minimax-code",
      "image": "ghcr.io/moonrend/acp-registry/minimax-code:0.9.3",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "根据 MiniMax Code 提示选择服务区域并登录",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查区域和 Coding Plan 访问权"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://agent.minimax.io"
    },
    {
      "id": "minion-code",
      "name": "Minion Code",
      "version": "0.1.45",
      "profileId": "minion-code",
      "image": "ghcr.io/moonrend/acp-registry/minion-code:0.1.45",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "先在 Minion Code 配置默认模型",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "启动异常请核对 Python 协议依赖版本"
      },
      "dist": {
        "kind": "uvx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/femto/minion-code"
    },
    {
      "id": "mistral-vibe",
      "name": "Mistral Vibe",
      "version": "3.2.9",
      "profileId": "mistral-vibe",
      "image": "ghcr.io/moonrend/acp-registry/mistral-vibe:3.2.9",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 Mistral 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "使用 Mistral 提供的密钥配置 Vibe",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查 Mistral 工作区和模型权限"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "MISTRAL_API_KEY"
        ]
      },
      "homepage": "https://github.com/mistralai/mistral-vibe"
    },
    {
      "id": "muse-code",
      "name": "Muse Code",
      "version": "1.5.5",
      "profileId": "muse-code",
      "image": "ghcr.io/moonrend/acp-registry/muse-code:1.5.5",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Muse Code 中完成账号验证",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认账号具备 Muse Code 访问权"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://dev.meta.ai/docs/muse-code"
    },
    {
      "id": "nova",
      "name": "Nova",
      "version": "1.1.71",
      "profileId": "nova",
      "image": "ghcr.io/moonrend/acp-registry/nova:1.1.71",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "按 Nova 提示配置服务和账号",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "核对 Nova 的区域与凭据来源"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/Compass-Agentic-Platform/nova"
    },
    {
      "id": "opencode",
      "name": "OpenCode",
      "version": "2.6.7",
      "profileId": "opencode",
      "image": "ghcr.io/moonrend/acp-registry/opencode:2.6.7",
      "ui": {
        "primary": "oauth",
        "flows": [
          {
            "mode": "oauth",
            "action": "terminal",
            "label": "连接提供商",
            "steps": [
              "在终端选择提供商，按该服务的提示登录",
              "返回后在新会话确认账号"
            ],
            "fields": []
          },
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 OpenAI 或 Anthropic 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key",
              "base_url",
              "model"
            ]
          },
          {
            "mode": "route",
            "action": "route",
            "label": "Zakura 路由",
            "steps": [
              "沿用空间的模型授权，无需填写个人密钥",
              "在新会话选择 zakura/ 开头的模型"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "已有配置",
            "steps": [
              "确认此代理在当前登录目录中已完成配置",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "更换提供商后重新选择模型，避免复用旧会话"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          },
          {
            "durable": "home",
            "runtime": "home",
            "sync": "none",
            "when": [
              "api_key"
            ]
          }
        ]
      },
      "auth": {
        "account": {
          "login": "opencode-auth",
          "credential": ".local/share/opencode/auth.json",
          "identity": "providers",
          "history": [
            ".local/share/opencode/opencode.db",
            ".local/share/opencode/storage"
          ]
        },
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "apiKeyEnv": [
          "OPENAI_API_KEY",
          "ANTHROPIC_API_KEY"
        ]
      },
      "homepage": "https://github.com/anomalyco/opencode",
      "integration": {
        "zakuraRoute": true,
        "modelPrefix": "zakura/"
      }
    },
    {
      "id": "pi-acp",
      "name": "pi ACP",
      "version": "0.0.36",
      "profileId": "pi",
      "image": "ghcr.io/moonrend/acp-registry/pi-acp:0.0.36",
      "ui": {
        "primary": "oauth",
        "flows": [
          {
            "mode": "oauth",
            "action": "terminal",
            "label": "提供商登录",
            "steps": [
              "从 /login 菜单选择提供商并确认授权。如果菜单尚未打开，请输入 /login",
              "返回后在新会话确认账号"
            ],
            "fields": []
          },
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 OpenAI 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "provider",
              "model",
              "api_key",
              "base_url"
            ]
          },
          {
            "mode": "route",
            "action": "route",
            "label": "Zakura 路由",
            "steps": [
              "沿用空间的模型授权，无需填写个人密钥",
              "在新会话选择 zakura/ 开头的模型"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "已有配置",
            "steps": [
              "确认此代理在当前登录目录中已完成配置",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认 pi 与 pi-acp 均可用，并检查模型前缀"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "state-home",
        "xdg": true,
        "artifacts": [
          {
            "durable": "home",
            "runtime": "home",
            "sync": "exit",
            "when": [
              "self",
              "oauth"
            ]
          }
        ]
      },
      "auth": {
        "account": {
          "login": "pi",
          "credential": ".pi/agent/auth.json",
          "identity": "providers",
          "history": [
            ".pi/agent/sessions"
          ]
        },
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "apiKeyEnv": [
          "OPENAI_API_KEY"
        ]
      },
      "homepage": "https://github.com/svkozak/pi-acp",
      "integration": {
        "zakuraRoute": true,
        "modelPrefix": "zakura/"
      }
    },
    {
      "id": "poolside",
      "name": "Poolside",
      "version": "1.0.16",
      "profileId": "poolside",
      "image": "ghcr.io/moonrend/acp-registry/poolside:1.0.16",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "使用组织提供的 Poolside 登录信息",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查 Poolside 实例和工作区授权"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/poolsideai/pool"
    },
    {
      "id": "qoder",
      "name": "Qoder CLI",
      "version": "1.2.7",
      "profileId": "qoder",
      "image": "ghcr.io/moonrend/acp-registry/qoder:1.2.7",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "个人令牌",
            "steps": [
              "填写 Qoder PAT",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "用 Qoder 账号完成终端登录",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "核对 Qoder 团队席位与账号区域"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "QODER_PERSONAL_ACCESS_TOKEN"
        ]
      },
      "homepage": "https://qoder.com"
    },
    {
      "id": "qwen-code",
      "name": "Qwen Code",
      "version": "0.33.1",
      "profileId": "qwen-code",
      "image": "ghcr.io/moonrend/acp-registry/qwen-code:0.33.1",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 DashScope 密钥",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key",
              "model"
            ]
          },
          {
            "mode": "route",
            "action": "route",
            "label": "Zakura 路由",
            "steps": [
              "沿用空间的模型授权，无需填写个人密钥",
              "在新会话选择空间已授权的模型"
            ],
            "fields": []
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Qwen Code 里选择模型服务并授权",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "核对 DashScope 的区域、模型与密钥"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "DASHSCOPE_API_KEY"
        ]
      },
      "homepage": "https://github.com/QwenLM/qwen-code",
      "integration": {
        "zakuraRoute": true
      }
    },
    {
      "id": "sigit",
      "name": "siGit Code",
      "version": "1.7.13",
      "profileId": "sigit",
      "image": "ghcr.io/moonrend/acp-registry/sigit:1.7.13",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "按 siGit Code 提示配置服务账号",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "确认账号的代码库访问范围与模型权限"
      },
      "dist": {
        "kind": "npx"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/getsigit/sigit"
    },
    {
      "id": "stakpak",
      "name": "Stakpak",
      "version": "0.3.88",
      "profileId": "stakpak",
      "image": "ghcr.io/moonrend/acp-registry/stakpak:0.3.88",
      "ui": {
        "primary": "api_key",
        "flows": [
          {
            "mode": "api_key",
            "action": "key",
            "label": "API Key",
            "steps": [
              "填写 Stakpak API Key",
              "保存后在新会话验证"
            ],
            "fields": [
              "api_key"
            ]
          },
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 Stakpak CLI 中连接工作区",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "检查 Stakpak 组织和项目的授权范围"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self",
          "api_key"
        ],
        "apiKeyEnv": [
          "STAKPAK_API_KEY"
        ]
      },
      "homepage": "https://github.com/stakpak/agent"
    },
    {
      "id": "vtcode",
      "name": "VT Code",
      "version": "0.195.2",
      "profileId": "vtcode",
      "image": "ghcr.io/moonrend/acp-registry/vtcode:0.195.2",
      "ui": {
        "primary": "self",
        "flows": [
          {
            "mode": "self",
            "action": "terminal",
            "label": "终端配置",
            "steps": [
              "在 VT Code 中选择提供商与模型",
              "完成后关闭终端，重新连接"
            ],
            "fields": []
          }
        ],
        "status": {
          "off": "未启用",
          "unknown": "账号待验证",
          "missing": "待填写",
          "ready": "已登录",
          "failed": "需要处理"
        },
        "recovery": "请确认使用 Linux 版并启用 ACP 支持"
      },
      "dist": {
        "kind": "binary"
      },
      "storage": {
        "mode": "files",
        "env": {
          "HOME": "${RUNTIME_DIR}"
        },
        "artifacts": [
          {
            "durable": ".credentials.json",
            "runtime": ".credentials.json",
            "sync": "exit",
            "when": [
              "self"
            ]
          }
        ]
      },
      "auth": {
        "modes": [
          "self"
        ]
      },
      "homepage": "https://github.com/vinhnx/VTCode"
    }
  ],
  "digest": "748e39832f610562"
} as AcpCuratedIndex;
