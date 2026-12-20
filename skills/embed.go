package skills

import _ "embed"

// TamigoSkillMD is the canonical Tamigo agent skill embedded into desktop
// binaries so Settings -> MCP can install ~/.agents/skills/tamigo/SKILL.md
// without depending on a local source checkout.
//
//go:embed tamigo/SKILL.md
var TamigoSkillMD []byte
