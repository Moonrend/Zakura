// GENERATED FILE - DO NOT EDIT.
// Snapshot of Moonrend/acp-registry dist/index.json.
// Refresh with: pnpm acp:sync-registry
import type { AcpCuratedIndex } from "./acp-registry-client.js";

export const ACP_REGISTRY_SNAPSHOT = {
  "schemaVersion": 1,
  "imagePrefix": "ghcr.io/moonrend/acp-registry",
  "agents": [
    {
      "id": "agoragentic-acp",
      "name": "Agoragentic",
      "version": "1.3.0",
      "profileId": "agoragentic-acp",
      "image": "ghcr.io/moonrend/acp-registry/agoragentic-acp:1.3.0",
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
        ]
      }
    },
    {
      "id": "amp-acp",
      "name": "Amp",
      "version": "0.9.0",
      "profileId": "amp",
      "image": "ghcr.io/moonrend/acp-registry/amp-acp:0.9.0",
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
        ]
      },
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
      }
    },
    {
      "id": "antigravity-acp",
      "name": "Google Antigravity",
      "version": "1.1.1",
      "profileId": "antigravity-acp",
      "image": "ghcr.io/moonrend/acp-registry/antigravity-acp:1.1.1",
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
        ]
      },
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
      }
    },
    {
      "id": "auggie",
      "name": "Auggie CLI",
      "version": "0.36.0",
      "profileId": "auggie",
      "image": "ghcr.io/moonrend/acp-registry/auggie:0.36.0",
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
        ]
      },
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
      }
    },
    {
      "id": "autohand",
      "name": "Autohand Code",
      "version": "0.2.1",
      "profileId": "autohand",
      "image": "ghcr.io/moonrend/acp-registry/autohand:0.2.1",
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
        ]
      },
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
      }
    },
    {
      "id": "claude-acp",
      "name": "Claude Agent",
      "version": "0.75.1",
      "profileId": "claude-code",
      "image": "ghcr.io/moonrend/acp-registry/claude-acp:0.75.1",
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
              "self"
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
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "account": {
          "login": "claude-token",
          "credential": ".claude/.credentials.json",
          "identity": "profile",
          "history": [
            ".claude/projects"
          ]
        }
      },
      "integration": {
        "sessionModeId": "default"
      },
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
      }
    },
    {
      "id": "cline",
      "name": "Cline",
      "version": "3.0.61",
      "profileId": "cline",
      "image": "ghcr.io/moonrend/acp-registry/cline:3.0.61",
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
        ]
      },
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
      }
    },
    {
      "id": "codebuddy-code",
      "name": "Codebuddy Code",
      "version": "2.147.0",
      "profileId": "codebuddy",
      "image": "ghcr.io/moonrend/acp-registry/codebuddy-code:2.147.0",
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
        ]
      },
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
      }
    },
    {
      "id": "codex-acp",
      "name": "Codex",
      "version": "1.10.0",
      "profileId": "codex",
      "image": "ghcr.io/moonrend/acp-registry/codex-acp:1.10.0",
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
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "apiKeyEnv": [
          "OPENAI_API_KEY"
        ],
        "noBrowserEnv": {
          "NO_BROWSER": "1"
        },
        "account": {
          "login": "codex-device",
          "credential": ".codex/auth.json",
          "identity": "id-token",
          "history": [
            ".codex/sessions",
            ".codex/archived_sessions"
          ]
        }
      },
      "integration": {
        "zakuraRoute": true
      },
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
      }
    },
    {
      "id": "cortex-code",
      "name": "Cortex Code",
      "version": "1.0.73",
      "profileId": "cortex-code",
      "image": "ghcr.io/moonrend/acp-registry/cortex-code:1.0.73",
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
        ]
      },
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
      }
    },
    {
      "id": "corust-agent",
      "name": "Corust Agent",
      "version": "0.6.0",
      "profileId": "corust-agent",
      "image": "ghcr.io/moonrend/acp-registry/corust-agent:0.6.0",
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
        ]
      },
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
      }
    },
    {
      "id": "crow-cli",
      "name": "crow-cli",
      "version": "0.1.24",
      "profileId": "crow-cli",
      "image": "ghcr.io/moonrend/acp-registry/crow-cli:0.1.24",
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
        ]
      },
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
      }
    },
    {
      "id": "cursor",
      "name": "Cursor",
      "version": "2026.09.02",
      "profileId": "cursor",
      "image": "ghcr.io/moonrend/acp-registry/cursor:2026.09.02",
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
      }
    },
    {
      "id": "deepagents",
      "name": "DeepAgents",
      "version": "0.1.7",
      "profileId": "deepagents",
      "image": "ghcr.io/moonrend/acp-registry/deepagents:0.1.7",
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
        ]
      },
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
      }
    },
    {
      "id": "devin",
      "name": "Devin",
      "version": "3000.6.14",
      "profileId": "devin",
      "image": "ghcr.io/moonrend/acp-registry/devin:3000.6.14",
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
        ]
      },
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
      }
    },
    {
      "id": "dimcode",
      "name": "DimCode",
      "version": "0.3.30",
      "profileId": "dimcode",
      "image": "ghcr.io/moonrend/acp-registry/dimcode:0.3.30",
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
        ]
      },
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
      }
    },
    {
      "id": "dirac",
      "name": "Dirac",
      "version": "0.5.10",
      "profileId": "dirac",
      "image": "ghcr.io/moonrend/acp-registry/dirac:0.5.10",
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
        ]
      },
      "integration": {
        "zakuraRoute": true,
        "env": {
          "DIRAC_PROVIDER": "openai",
          "DIRAC_API_KEY": "${managed.zakura_api_key}",
          "DIRAC_BASE_URL": "${managed.zakura_base_url}",
          "DIRAC_MODEL": "${managed.model}"
        }
      },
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
      }
    },
    {
      "id": "factory-droid",
      "name": "Factory Droid",
      "version": "0.213.0",
      "profileId": "factory-droid",
      "image": "ghcr.io/moonrend/acp-registry/factory-droid:0.213.0",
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
        ]
      },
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
      }
    },
    {
      "id": "fast-agent",
      "name": "fast-agent",
      "version": "0.10.1",
      "profileId": "fast-agent",
      "image": "ghcr.io/moonrend/acp-registry/fast-agent:0.10.1",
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
        ]
      },
      "integration": {
        "zakuraRoute": true,
        "env": {
          "FAST_AGENT_MODEL": "generic.${managed.model}",
          "GENERIC__API_KEY": "${managed.zakura_api_key}",
          "GENERIC__BASE_URL": "${managed.zakura_base_url}",
          "GENERIC__DEFAULT_MODEL": "${managed.model}"
        }
      },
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
      }
    },
    {
      "id": "fx-acp",
      "name": "fx",
      "version": "0.0.7",
      "profileId": "fx",
      "image": "ghcr.io/moonrend/acp-registry/fx-acp:0.0.7",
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
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "account": {
          "login": "fx-login"
        }
      },
      "description": "fx CLI（fx acp）— Vercel AI Gateway 驱动的编码代理",
      "homepage": "https://fx.sh",
      "integration": {
        "zakuraRoute": true
      },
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
      }
    },
    {
      "id": "gemini",
      "name": "Gemini CLI",
      "version": "0.58.0",
      "profileId": "gemini-cli",
      "image": "ghcr.io/moonrend/acp-registry/gemini:0.58.0",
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
          "oauth",
          "api_key"
        ],
        "account": {
          "login": "gemini",
          "credential": ".gemini/oauth_creds.json",
          "identity": "id-token",
          "history": [
            ".gemini/tmp"
          ]
        }
      },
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
      }
    },
    {
      "id": "github-copilot-cli",
      "name": "GitHub Copilot",
      "version": "1.0.83",
      "profileId": "copilot",
      "image": "ghcr.io/moonrend/acp-registry/github-copilot-cli:1.0.83",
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
          "oauth",
          "api_key"
        ],
        "account": {
          "login": "copilot",
          "history": [
            ".copilot/session-state"
          ]
        }
      },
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
      }
    },
    {
      "id": "glm-acp-agent",
      "name": "GLM Agent",
      "version": "1.8.0",
      "profileId": "glm-acp-agent",
      "image": "ghcr.io/moonrend/acp-registry/glm-acp-agent:1.8.0",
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
        ]
      },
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
      }
    },
    {
      "id": "goose",
      "name": "goose",
      "version": "1.49.0",
      "profileId": "goose",
      "image": "ghcr.io/moonrend/acp-registry/goose:1.49.0",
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
        ]
      },
      "integration": {
        "zakuraRoute": true,
        "env": {
          "GOOSE_PROVIDER": "openai",
          "GOOSE_MODEL": "${managed.model}",
          "OPENAI_API_KEY": "${managed.zakura_api_key}",
          "OPENAI_HOST": "${managed.zakura_base_url}",
          "OPENAI_BASE_PATH": "chat/completions"
        }
      },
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
      }
    },
    {
      "id": "grok-build",
      "name": "Grok Build",
      "version": "1.0.24",
      "profileId": "grok",
      "image": "ghcr.io/moonrend/acp-registry/grok-build:1.0.24",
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
          "oauth",
          "api_key"
        ],
        "account": {
          "login": "grok-device",
          "credential": ".grok/auth.json",
          "identity": "id-token",
          "history": [
            ".grok/sessions"
          ]
        }
      },
      "integration": {
        "zakuraRoute": true
      },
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
      }
    },
    {
      "id": "harn",
      "name": "Harn",
      "version": "0.10.133",
      "profileId": "harn",
      "image": "ghcr.io/moonrend/acp-registry/harn:0.10.133",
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
        ]
      },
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
      }
    },
    {
      "id": "hermes-acp",
      "name": "Hermes",
      "version": "0.19.0",
      "profileId": "hermes",
      "image": "ghcr.io/moonrend/acp-registry/hermes-acp:0.19.0",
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
        "modes": [
          "self",
          "api_key"
        ],
        "account": {
          "login": "hermes",
          "credential": "auth.json",
          "identity": "profile"
        }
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
      },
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
      }
    },
    {
      "id": "junie",
      "name": "Junie",
      "version": "3123.7.0",
      "profileId": "junie",
      "image": "ghcr.io/moonrend/acp-registry/junie:3123.7.0",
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
      }
    },
    {
      "id": "kilo",
      "name": "Kilo",
      "version": "7.5.16",
      "profileId": "kilo",
      "image": "ghcr.io/moonrend/acp-registry/kilo:7.5.16",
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
        ]
      },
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
      }
    },
    {
      "id": "kimi",
      "name": "Kimi CLI",
      "version": "1.50.0",
      "profileId": "kimi-code",
      "image": "ghcr.io/moonrend/acp-registry/kimi:1.50.0",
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
          "oauth",
          "api_key"
        ],
        "account": {
          "login": "kimi",
          "credential": ".kimi/credentials/kimi-code.json",
          "identity": "profile",
          "history": [
            ".kimi/sessions"
          ]
        }
      },
      "integration": {
        "zakuraRoute": true
      },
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
      }
    },
    {
      "id": "kiro-acp",
      "name": "Kiro CLI",
      "version": "2.21.1",
      "profileId": "kiro",
      "image": "ghcr.io/moonrend/acp-registry/kiro-acp:2.21.1",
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
        "modes": [
          "self"
        ],
        "account": {
          "login": "kiro-login"
        }
      },
      "description": "AWS Kiro CLI（kiro-cli acp）— 支持 AGENTS.md、Skills 与 MCP",
      "homepage": "https://kiro.dev",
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
      }
    },
    {
      "id": "minion-code",
      "name": "Minion Code",
      "version": "0.1.44",
      "profileId": "minion-code",
      "image": "ghcr.io/moonrend/acp-registry/minion-code:0.1.44",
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
        ]
      },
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
      }
    },
    {
      "id": "mistral-vibe",
      "name": "Mistral Vibe",
      "version": "2.24.1",
      "profileId": "mistral-vibe",
      "image": "ghcr.io/moonrend/acp-registry/mistral-vibe:2.24.1",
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
        ]
      },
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
      }
    },
    {
      "id": "nova",
      "name": "Nova",
      "version": "1.1.37",
      "profileId": "nova",
      "image": "ghcr.io/moonrend/acp-registry/nova:1.1.37",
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
        ]
      },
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
      }
    },
    {
      "id": "opencode",
      "name": "OpenCode",
      "version": "1.18.29",
      "profileId": "opencode",
      "image": "ghcr.io/moonrend/acp-registry/opencode:1.18.29",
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
        "modes": [
          "self",
          "oauth",
          "api_key"
        ],
        "account": {
          "login": "opencode-auth",
          "credential": ".local/share/opencode/auth.json",
          "identity": "providers",
          "history": [
            ".local/share/opencode/opencode.db",
            ".local/share/opencode/storage"
          ]
        }
      },
      "integration": {
        "zakuraRoute": true,
        "modelPrefix": "zakura/"
      },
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
      }
    },
    {
      "id": "pi-acp",
      "name": "pi ACP",
      "version": "0.0.33-zakura.1",
      "profileId": "pi",
      "image": "ghcr.io/moonrend/acp-registry/pi-acp:0.0.33-zakura.1",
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
          "oauth",
          "api_key"
        ],
        "account": {
          "login": "pi",
          "credential": ".pi/agent/auth.json",
          "identity": "providers",
          "history": [
            ".pi/agent/sessions"
          ]
        }
      },
      "integration": {
        "zakuraRoute": true,
        "modelPrefix": "zakura/"
      },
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
      }
    },
    {
      "id": "poolside",
      "name": "Poolside",
      "version": "1.0.16",
      "profileId": "poolside",
      "image": "ghcr.io/moonrend/acp-registry/poolside:1.0.16",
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
        ]
      },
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
      }
    },
    {
      "id": "qoder",
      "name": "Qoder CLI",
      "version": "0.2.14",
      "profileId": "qoder",
      "image": "ghcr.io/moonrend/acp-registry/qoder:0.2.14",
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
        ]
      },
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
      }
    },
    {
      "id": "qwen-code",
      "name": "Qwen Code",
      "version": "0.23.0",
      "profileId": "qwen-code",
      "image": "ghcr.io/moonrend/acp-registry/qwen-code:0.23.0",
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
        ]
      },
      "integration": {
        "zakuraRoute": true
      },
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
      }
    },
    {
      "id": "sigit",
      "name": "siGit Code",
      "version": "1.5.7",
      "profileId": "sigit",
      "image": "ghcr.io/moonrend/acp-registry/sigit:1.5.7",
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
        ]
      },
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
      }
    },
    {
      "id": "stakpak",
      "name": "Stakpak",
      "version": "0.3.88",
      "profileId": "stakpak",
      "image": "ghcr.io/moonrend/acp-registry/stakpak:0.3.88",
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
        ]
      },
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
      }
    },
    {
      "id": "vtcode",
      "name": "VT Code",
      "version": "0.96.14",
      "profileId": "vtcode",
      "image": "ghcr.io/moonrend/acp-registry/vtcode:0.96.14",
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
        ]
      },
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
      }
    }
  ],
  "digest": "40250a6a71b76b64"
} as AcpCuratedIndex;
