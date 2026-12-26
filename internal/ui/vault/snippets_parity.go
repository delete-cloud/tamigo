package vault

import (
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	snipParityPageTitle         = "snippets.parity.page_title"
	snipParityNewSnippet        = "snippets.parity.new_snippet"
	snipParityEditTitle         = "snippets.parity.edit_title"
	snipParitySearch            = "snippets.parity.search"
	snipParityEmptyAll          = "snippets.parity.empty_all"
	snipParityUntitled          = "snippets.parity.untitled"
	snipParityRunEllipsis       = "snippets.parity.run_ellipsis"
	snipParityEditEllipsis      = "snippets.parity.edit_ellipsis"
	snipParityDuplicate         = "snippets.parity.duplicate"
	snipParityCopyCommand       = "snippets.parity.copy_command"
	snipParityDeleteEllipsis    = "snippets.parity.delete_ellipsis"
	snipParityNoCommand         = "snippets.parity.no_command"
	snipParityPickerLead        = "snippets.parity.picker_lead"
	snipParityDeleteUntitled    = "snippets.parity.delete_untitled_msg"
	snipParityDeleteNamed       = "snippets.parity.delete_named_msg"
	snipParityRunNamed          = "snippets.parity.run_named"
	snipParityRestartNginx      = "snippets.parity.restart_nginx"
	snipParityCommandCaption    = "snippets.parity.command_caption"
	snipParityOptional          = "snippets.parity.optional"
	snipParityCreate            = "snippets.parity.create"
	snipParityOK                = "snippets.parity.ok"
	fwdParityPageTitle          = "forwards.parity.title"
	fwdParityStopAll            = "forwards.parity.stop_all"
	fwdParityEmptyAll           = "forwards.parity.empty_all"
	fwdParityCopySSH            = "forwards.parity.copy_ssh"
	fwdParityEditEllipsis       = "forwards.parity.edit_ellipsis"
	fwdParityDuplicate          = "forwards.parity.duplicate"
	fwdParityDeleteEllipsis     = "forwards.parity.delete_ellipsis"
	fwdParityColDirection       = "forwards.parity.col_direction"
	fwdParityColBind            = "forwards.parity.col_bind"
	fwdParityColThrough         = "forwards.parity.col_through"
	fwdParityColTarget          = "forwards.parity.col_target"
	fwdParityColStatus          = "forwards.parity.col_status"
	fwdParityLocalTag           = "forwards.parity.local_tag"
	fwdParityRemoteTag          = "forwards.parity.remote_tag"
	fwdParityActive             = "forwards.parity.active"
	fwdParityOff                = "forwards.parity.off"
	fwdParityListenLocal        = "forwards.parity.listen_local"
	fwdParityListenRemote       = "forwards.parity.listen_remote"
	fwdParityLeadLocal          = "forwards.parity.lead_local"
	fwdParityLeadRemote         = "forwards.parity.lead_remote"
	fwdParityOrientationCaption = "forwards.parity.orientation_label"
	fwdParityBindPortCaption    = "forwards.parity.bind_port_label"
	fwdParityForwardThrough     = "forwards.parity.forward_through"
	fwdParityTargetHostCaption  = "forwards.parity.target_host_label"
	fwdParityTargetPortCaption  = "forwards.parity.target_port_label"
	fwdParityEquivCaption       = "forwards.parity.equiv_label"
	fwdParityChooseServer       = "forwards.parity.choose_server"
	fwdParityDeleteMsg          = "forwards.parity.delete_msg"
)

var snipParitySymbolChoices = []string{
	"terminal", "chevron.left.forwardslash.chevron.right", "arrow.clockwise", "power",
	"trash", "externaldrive", "cpu", "memorychip", "network", "globe", "lock", "key",
	"shippingbox", "hammer", "wrench.and.screwdriver", "doc.text", "folder", "clock",
	"bolt", "flame", "ladybug", "chart.bar", "server.rack", "magnifyingglass",
}

func snipParityIconForSF(sf string) theme.IconName {
	switch sf {
	case "terminal":
		return theme.IconTerminal
	case "chevron.left.forwardslash.chevron.right":
		return theme.IconCodeXML
	case "arrow.clockwise":
		return theme.IconRefreshCW
	case "power":
		return theme.IconPlug
	case "trash":
		return theme.IconTrash
	case "externaldrive":
		return theme.IconHardDrive
	case "cpu":
		return theme.IconCPU
	case "memorychip":
		return theme.IconMemoryStick
	case "network":
		return theme.IconNetwork
	case "globe":
		return theme.IconGlobe
	case "lock":
		return theme.IconLock
	case "key":
		return theme.IconKeyRound
	case "shippingbox":
		return theme.IconPackage
	case "hammer":
		return theme.IconSettings
	case "wrench.and.screwdriver":
		return theme.IconSlidersHoriz
	case "doc.text":
		return theme.IconFileText
	case "folder":
		return theme.IconFolder
	case "clock":
		return theme.IconClock
	case "bolt":
		return theme.IconZap
	case "flame":
		return theme.IconSparkles
	case "ladybug":
		return theme.IconBot
	case "chart.bar":
		return theme.IconGauge
	case "server.rack":
		return theme.IconServer
	case "magnifyingglass":
		return theme.IconSearch
	default:
		return theme.IconTerminal
	}
}

func snipParityCaption(text string) ui.Element {
	return theme.CapsLabel(text, theme.CInkTertiary).Style(s.Height(14), s.Shrink(0), s.SingleLine(true))
}

func snipParityFormField(caption string, control func(), extra ...s.Attr) ui.Element {
	return ui.Column().Style(append([]s.Attr{s.Width(s.Fill), s.Gap(6)}, extra...)...).Children(func() {
		snipParityCaption(caption)
		control()
	})
}
