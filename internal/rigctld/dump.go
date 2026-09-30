package rigctld

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// levelGran / parmGran are the lines upstream rigctld emits for the IC-910,
// byte for byte (captured from Hamlib's rigctld -m 3044). They include the
// int/float union artifacts of upstream's printing code (e.g. 1065353216 is
// 1.0f printed as an int); netrigctl clients parse exactly this.
const (
	levelGran = "level_gran=0=0,20,10;1=0,12,0;2=0,20,1;3=0,1065353216,998277249;4=0,1065353216,998277249;5=0,1065353216,998277249;6=-1200,1200,20;7=0,0,0;8=0,1,0.0666667;9=0,1,0.00392157;10=0,1,0.00392157;11=4.2039e-43,1.26117e-42,7.00649e-45;12=0.05,1,0.00392157;13=0,1,0.00392157;14=5.60519e-45,8.40779e-44,1.4013e-45;15=1.4013e-45,4.48416e-42,1.4013e-44;16=0,1,0.01;17=0,0,0;18=4.2039e-44,4.2039e-42,1.4013e-45;19=0,0,0;20=0,0,0;21=0,1,0.00392157;22=0,1,0.00392157;23=0,0,0;24=0,0,0;25=4.2039e-44,4.2039e-42,1.4013e-45;26=0,3.57331e-43,0;27=0,0,0;28=0,5,0.00392157;29=0,1,0.00833333;30=0,8.40779e-44,0;31=0,0,0;32=0,1,0.00392157;33=0,1,0.00392157;34=0,1,0.00392157;35=0,1,0.00392157;36=0,0,0;37=0,1,0.00392157;38=0,10,1;39=0,100,0.00392157;40=0,0,0;41=0,0,0;42=0,0,0;43=0,0,0;44=0,0,0;45=0,0,0;46=0,0,0;47=0,0,0;48=0,0,0;49=0,2.24208e-44,1.4013e-45;50=0,1,0.00392157;51=0,0,0;52=0,8,0.1;53=0,0,0;54=0,0,0;55=0,0,0;56=0,0,0;57=0,0,0;58=0,0,0;59=0,0,0;60=0,0,0;61=0,0,0;62=0,0,0;63=0,0,0;"
	parmGran  = "parm_gran=0=0,20,10;1=0,12,0;2=0,20,1;3=0,1065353216,998277249;4=0,1065353216,998277249;5=0,1065353216,998277249;6=-1200,1200,20;7=0,0,0;8=0,0,0;9=0,0,0;10=0,0,0;11=0,0,0;12=0,0,0;13=0,0,0;14=0,0,0;15=0,0,0;16=0,0,0;17=0,0,0;18=0,0,0;19=0,0,0;20=0,0,0;21=0,0,0;22=0,0,0;23=0,0,0;24=0,0,0;25=0,0,0;26=0,0,0;27=0,0,0;28=0,0,0;29=0,0,0;30=0,0,0;31=0,0,0;32=0,0,0;33=0,0,0;34=0,0,0;35=0,0,0;36=0,0,0;37=0,0,0;38=0,0,0;39=0,0,0;40=0,0,0;41=0,0,0;42=0,0,0;43=0,0,0;44=0,0,0;45=0,0,0;46=0,0,0;47=0,0,0;48=0,0,0;49=0,0,0;50=0,0,0;51=0,0,0;52=0,0,0;53=0,0,0;54=0,0,0;55=0,0,0;56=0,0,0;57=0,0,0;58=0,0,0;59=0,0,0;60=0,0,0;61=0,0,0;62=0,0,0;63=0,0,0;"
)

// capability masks derived from the rig tables.
func funcMask(set bool) uint64 {
	var m uint64
	for _, f := range rig.Funcs() {
		if set || f.Get {
			m |= 1 << f.Index
		}
	}
	return m
}

func levelMask(set bool) uint64 {
	var m uint64
	for _, l := range rig.Levels() {
		if (set && l.Set) || (!set && l.Get) {
			m |= 1 << l.Index
		}
	}
	return m
}

func freqLine(r rig.FreqRange) string {
	return fmt.Sprintf("%d.000000 %d.000000 0x%x %d %d 0x%x 0x%x\n",
		r.Start, r.End, r.Modes, r.LowMW, r.HighMW, uint32(rig.IC910VFOs), 0)
}

// dumpState is rigctl_parse.c dump_state for the IC-910. The key=value block
// is only emitted once any client has run \chk_vfo (upstream's
// chk_vfo_executed compatibility switch for Hamlib 3.3 clients).
func dumpState(withKV bool) string {
	var b strings.Builder
	b.WriteString("1\n")
	fmt.Fprintf(&b, "%d\n", rig.Model)
	b.WriteString("0\n")
	for _, r := range rig.RxRanges {
		b.WriteString(freqLine(r))
	}
	b.WriteString("0 0 0 0 0 0 0\n")
	for _, r := range rig.TxRanges {
		b.WriteString(freqLine(r))
	}
	b.WriteString("0 0 0 0 0 0 0\n")
	for _, ts := range rig.TuningSteps {
		fmt.Fprintf(&b, "0x%x %d\n", ts.Modes, ts.Hz)
	}
	b.WriteString("0 0\n")
	for _, f := range rig.Filters {
		fmt.Fprintf(&b, "0x%x %d\n", f.Modes, f.Width)
	}
	b.WriteString("0 0\n")
	b.WriteString("0\n0\n0\n0\n") // max_rit, max_xit, max_ifshift, announces
	for _, p := range rig.PreampList {
		fmt.Fprintf(&b, "%d ", p)
	}
	b.WriteString("\n")
	for _, a := range rig.AttList {
		fmt.Fprintf(&b, "%d ", a)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "0x%x\n0x%x\n0x%x\n0x%x\n0x0\n0x0\n",
		funcMask(false), funcMask(true), levelMask(false), levelMask(true))
	if !withKV {
		return b.String()
	}
	fmt.Fprintf(&b, "vfo_ops=0x%x\n", uint32(rig.IC910VFOOps))
	b.WriteString("ptt_type=0x1\n")
	b.WriteString("targetable_vfo=0x0\n")
	b.WriteString("has_set_vfo=1\nhas_get_vfo=0\nhas_set_freq=1\nhas_get_freq=1\n")
	b.WriteString("has_set_conf=1\nhas_get_conf=1\nhas_power2mW=0\nhas_mW2power=0\n")
	b.WriteString("has_get_ant=0\nhas_set_ant=0\ntimeout=1000\n")
	fmt.Fprintf(&b, "rig_model=%d\n", rig.Model)
	fmt.Fprintf(&b, "rigctld_version=%s\n", HamlibVersion)
	b.WriteString("ctcss_list=")
	for _, t := range rig.CTCSSTones {
		fmt.Fprintf(&b, " %d.%d", t/10, t%10)
	}
	b.WriteString("\n")
	b.WriteString(levelGran + "\n")
	b.WriteString(parmGran + "\n")
	fmt.Fprintf(&b, "rig_model=%d\n", rig.Model)
	fmt.Fprintf(&b, "hamlib_version=%s\n", HamlibVersion)
	b.WriteString("done\n")
	return b.String()
}

func hDumpState(c *call) int {
	c.out.WriteString(dumpState(c.srv.chkVFOExecuted.Load()))
	return rOK
}

//go:embed assets/dump_caps.tmpl
var dumpCapsTmpl string

func hDumpCaps(c *call) int {
	c.out.WriteString(strings.Replace(dumpCapsTmpl, "%HAMLIB%", HamlibVersion, 1))
	return rOK
}

func hDumpConf(c *call) int {
	c.out.WriteString("model: IC-910\n")
	return rOK
}

var rigErrors = []string{
	"Command completed successfully", "Invalid parameter", "Invalid configuration",
	"Memory shortage", "Feature not implemented", "Communication timed out", "IO error",
	"Internal Hamlib error", "Protocol error", "Command rejected by the rig",
	"Command performed, but arg truncated, result not guaranteed", "Feature not available",
	"Target VFO unaccessible", "Communication bus error", "Communication bus collision",
	"NULL RIG handle or invalid pointer parameter", "Invalid VFO",
	"Argument out of domain of func", "Function deprecated",
	"Security error password not provided or crypto failure", "Rig is not powered on",
	"Limit exceeded", "Access denied",
}

// usage is usage_rig: the two-column command list, then the error codes.
func usage() string {
	var b strings.Builder
	b.WriteString("Commands (some may not be available for this rig):\n")
	column, wrapped := 1, false
	for _, e := range table {
		c := byte('?')
		if e.cmd >= 0x20 && e.cmd < 0x7f {
			c = e.cmd
		}
		fmt.Fprintf(&b, "%c: %-19s(", c, e.name)
		nb := 20
		if e.arg[0] != "" && e.flags&argIn1 != 0 {
			b.WriteString(e.arg[0])
			nb -= len(e.arg[0])
		}
		if e.arg[1] != "" && e.flags&argIn2 != 0 {
			b.WriteString("," + e.arg[1])
			nb -= len(e.arg[1]) + 1
		}
		if e.arg[2] != "" && e.flags&argIn3 != 0 {
			b.WriteString("," + e.arg[2])
			nb -= len(e.arg[2]) + 1
		}
		if nb < 1 || column == 2 || wrapped {
			b.WriteString(")\n")
			wrapped = nb < 1 && column == 1
			column = 1
		} else {
			b.WriteString(")" + strings.Repeat(" ", nb))
			column++
		}
	}
	b.WriteString("\n\nIn interactive mode prefix long command names with '\\', e.g. '\\dump_state'\n\n" +
		"The special command '-' is used to read further commands from standard input\n" +
		"Commands and arguments read from standard input must be white space separated,\n" +
		"comments are allowed, comments start with the # character and continue to the\n" +
		"end of the line.\n")
	b.WriteString("\nError codes and messages\n")
	for i, m := range rigErrors {
		b.WriteString("-" + strconv.Itoa(i) + " - " + m + "\n")
	}
	b.WriteString("\nReport bugs to <hamlib-developer@lists.sourceforge.net>.\n")
	return b.String()
}
