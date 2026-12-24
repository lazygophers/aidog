package platform

// Wire names of Rust's Protocol enum in declaration order (serde lists them in its error text).

import "strings"

var protocols = strings.Fields(`anthropic openai openai_responses openai_completions gemini typesafe mock glm glm_coding glm_en glm_coding_en kimi kimi_coding kimi_en intern_inkstone minimax minimax_en minimax_coding codex cline cline_pass bailian bailian_us_global bailian_us_local bailian_hk_global bailian_hk_local bailian_coding bailian_en bailian_coding_en deepseek stepfun stepfun_en tencent_tokenhub tencent_tokenhub_intl tencent_coding doubao byteplus qianfan qianfan_coding xiaomi_mimo xiaomi_mimo_coding xiaomi_mimo_coding_en longcat sensenova sensenova_en openrouter siliconflow siliconflow_en aihubmix dmxapi modelscope shengsuanyun atlascloud novita therouter cherryin packycode cubence aigocode rightcode aicodemirror nvidia pateway ccsub apikeyfun sudocode claudeapi claudecn runapi relaxycode crazyrouter sssaicode compshare compshare_coding micu ctok eflowcode lemondata pipellm opencode opencode_zen tokenrhythm commandcode litellm meta mistral xai magpie newapi passthrough devin unknown`)
