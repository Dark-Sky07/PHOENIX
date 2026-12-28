package smartdns

// Pack defines a built-in, toggleable collection of sanctioned domains.
type Pack struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Domains     []string `json:"domains"`
}

// PackInfo exposes pack metadata, domain count, and enabled state to the API/UI.
type PackInfo struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Count       int      `json:"count"`
	Enabled     bool     `json:"enabled"`
	Domains     []string `json:"domains"`
}

var builtinPacks = []Pack{
	{
		ID:          "ai",
		Name:        "AI & LLM Platforms",
		Description: "OpenAI, Anthropic, Google Gemini, Perplexity, HuggingFace, Groq, Cursor, and related APIs.",
		Domains: []string{
			"openai.com",
			"chatgpt.com",
			"oaistatic.com",
			"oaiusercontent.com",
			"anthropic.com",
			"claude.ai",
			"gemini.google.com",
			"aistudio.google.com",
			"generativelanguage.googleapis.com",
			"makersuite.google.com",
			"deepmind.com",
			"perplexity.ai",
			"huggingface.co",
			"hf.co",
			"groq.com",
			"cursor.sh",
			"cursor.com",
			"mistral.ai",
			"cohere.com",
			"cohere.ai",
			"elevenlabs.io",
			"midjourney.com",
			"stability.ai",
			"openrouter.ai",
			"x.ai",
			"grok.com",
		},
	},
	{
		ID:          "dev",
		Name:        "Developer Tools & Registries",
		Description: "Docker Hub, GitHub Packages/Copilot, npm, PyPI, Go proxy, JetBrains, Maven, Gradle, and Terraform.",
		Domains: []string{
			"docker.com",
			"docker.io",
			"hub.docker.com",
			"registry-1.docker.io",
			"auth.docker.io",
			"production.cloudflare.docker.com",
			"ghcr.io",
			"githubcopilot.com",
			"copilot-proxy.githubusercontent.com",
			"npmjs.org",
			"registry.npmjs.org",
			"pypi.org",
			"files.pythonhosted.org",
			"proxy.golang.org",
			"sum.golang.org",
			"jetbrains.com",
			"jetbrains.space",
			"maven.org",
			"gradle.org",
			"terraform.io",
			"registry.terraform.io",
			"hashicorp.com",
			"crates.io",
			"static.crates.io",
			"nuget.org",
			"rubygems.org",
		},
	},
	{
		ID:          "cloud",
		Name:        "Cloud & SaaS Services",
		Description: "AWS, GCP, Azure, Vercel, Netlify, DigitalOcean, Sentry, Datadog, Linear, Notion, and Slack.",
		Domains: []string{
			"amazonaws.com",
			"aws.amazon.com",
			"console.aws.amazon.com",
			"cloud.google.com",
			"azure.com",
			"portal.azure.com",
			"vercel.com",
			"vercel.app",
			"netlify.com",
			"netlify.app",
			"digitalocean.com",
			"linode.com",
			"vultr.com",
			"sentry.io",
			"datadoghq.com",
			"linear.app",
			"notion.so",
			"notion.site",
			"slack.com",
			"slack-edge.com",
			"supabase.com",
			"supabase.co",
			"render.com",
			"fly.io",
			"postman.com",
			"gitlab.com",
		},
	},
	{
		ID:          "gaming",
		Name:        "Gaming Platforms",
		Description: "Epic Games, Riot/Valorant, EA/Origin, Ubisoft, Battle.net, Supercell, and related services.",
		Domains: []string{
			"epicgames.com",
			"unrealengine.com",
			"riotgames.com",
			"playvalorant.com",
			"leagueoflegends.com",
			"ea.com",
			"origin.com",
			"ubisoft.com",
			"ubi.com",
			"battle.net",
			"blizzard.com",
			"supercell.com",
			"supercellid.com",
			"playstation.com",
			"playstation.net",
			"xbox.com",
			"xboxlive.com",
			"steampowered.com",
			"steamcommunity.com",
		},
	},
	{
		ID:          "media",
		Name:        "Design & Media Services",
		Description: "Spotify, SoundCloud, Tidal, Canva, Figma, Adobe, Twitch, and Medium.",
		Domains: []string{
			"spotify.com",
			"scdn.co",
			"soundcloud.com",
			"sndcdn.com",
			"tidal.com",
			"canva.com",
			"figma.com",
			"adobe.com",
			"adobe.io",
			"behance.net",
			"twitch.tv",
			"ttvnw.net",
			"medium.com",
			"dribbble.com",
		},
	},
	{
		ID:          "crypto",
		Name:        "Crypto & Web3 APIs",
		Description: "Binance, Bybit, OKX, Coinbase, Kraken, Infura, and Alchemy.",
		Domains: []string{
			"binance.com",
			"binance.vision",
			"bybit.com",
			"okx.com",
			"coinbase.com",
			"kraken.com",
			"infura.io",
			"alchemy.com",
			"metamask.io",
			"etherscan.io",
			"coingecko.com",
			"coinmarketcap.com",
		},
	},
}

// AllPacks returns a copy of all built-in sanctioned site packs.
func AllPacks() []Pack {
	out := make([]Pack, len(builtinPacks))
	for i, p := range builtinPacks {
		out[i] = Pack{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Domains:     append([]string(nil), p.Domains...),
		}
	}
	return out
}

// PackByID returns the pack matching id, or false if not found.
func PackByID(id string) (Pack, bool) {
	for _, p := range builtinPacks {
		if p.ID == id {
			return Pack{
				ID:          p.ID,
				Name:        p.Name,
				Description: p.Description,
				Domains:     append([]string(nil), p.Domains...),
			}, true
		}
	}
	return Pack{}, false
}

// BuildPackInfos combines built-in packs with the user's enabled list.
func BuildPackInfos(enabled []string) []PackInfo {
	enabledSet := make(map[string]struct{}, len(enabled))
	for _, id := range enabled {
		enabledSet[id] = struct{}{}
	}
	out := make([]PackInfo, len(builtinPacks))
	for i, p := range builtinPacks {
		_, isOn := enabledSet[p.ID]
		out[i] = PackInfo{
			ID:          p.ID,
			Name:        p.Name,
			Description: p.Description,
			Count:       len(p.Domains),
			Enabled:     isOn,
			Domains:     append([]string(nil), p.Domains...),
		}
	}
	return out
}
