package main

import (
	"encoding/binary"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// linkMessage encodes one RTM_NEWLINK message of a dump: header, ifinfomsg, IFLA_IFNAME.
func linkMessage(index int32, name string, flags uint32) []byte {
	nameAttribute := make([]byte, unix.SizeofRtAttr+len(name)+1)
	binary.NativeEndian.PutUint16(nameAttribute[0:2], uint16(len(nameAttribute)))
	binary.NativeEndian.PutUint16(nameAttribute[2:4], unix.IFLA_IFNAME)
	copy(nameAttribute[unix.SizeofRtAttr:], name)
	for len(nameAttribute)%4 != 0 {
		nameAttribute = append(nameAttribute, 0)
	}
	message := make([]byte, unix.NLMSG_HDRLEN+unix.SizeofIfInfomsg, unix.NLMSG_HDRLEN+unix.SizeofIfInfomsg+len(nameAttribute))
	message = append(message, nameAttribute...)
	binary.NativeEndian.PutUint32(message[0:4], uint32(len(message)))
	binary.NativeEndian.PutUint16(message[4:6], unix.RTM_NEWLINK)
	binary.NativeEndian.PutUint32(message[unix.NLMSG_HDRLEN+4:], uint32(index))
	binary.NativeEndian.PutUint32(message[unix.NLMSG_HDRLEN+8:], flags)
	return message
}

func doneMessage() []byte {
	message := make([]byte, unix.NLMSG_HDRLEN+4)
	binary.NativeEndian.PutUint32(message[0:4], uint32(len(message)))
	binary.NativeEndian.PutUint16(message[4:6], unix.NLMSG_DONE)
	return message
}

func TestLoopbackParsesTheLinkDump(t *testing.T) {
	dump := append(linkMessage(1, "lo", unix.IFF_UP|unix.IFF_LOOPBACK|unix.IFF_RUNNING), doneMessage()...)
	links, err := parseLinkMessages(dump)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].name != "lo" || links[0].index != 1 || links[0].flags&unix.IFF_UP == 0 {
		t.Fatalf("links: %+v", links)
	}
	loopback, err := findOnlyLoopbackLink(links)
	if err != nil || loopback.index != 1 {
		t.Fatalf("lo: %+v, %v", loopback, err)
	}
}

// A namespace with another link, or without lo (runsc --network=host), fails closed and names the minimum release.
func TestLoopbackRefusesANamespaceThatIsNotLoopbackOnly(t *testing.T) {
	cases := map[string]struct {
		links []sessionLink
		want  string
	}{
		"another link": {[]sessionLink{{1, "lo", unix.IFF_UP | unix.IFF_LOOPBACK}, {2, "eth0", unix.IFF_UP}}, "links other than lo (eth0)"},
		"no lo":        {nil, "has no lo"},
	}
	for name, testCase := range cases {
		_, err := findOnlyLoopbackLink(testCase.links)
		if err == nil || !strings.Contains(err.Error(), testCase.want) || !strings.Contains(err.Error(), gvisorMinimumRelease) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestLoopbackSetLinkUpRequest(t *testing.T) {
	request := buildSetLinkUpRequest(7, 1)
	messages, err := syscall.ParseNetlinkMessage(request)
	if err != nil || len(messages) != 1 {
		t.Fatalf("request: %v %d", err, len(messages))
	}
	header := messages[0].Header
	if header.Type != unix.RTM_NEWLINK || header.Flags != unix.NLM_F_REQUEST|unix.NLM_F_ACK || header.Seq != 1 {
		t.Fatalf("header: %+v", header)
	}
	info := messages[0].Data
	if index := binary.NativeEndian.Uint32(info[4:8]); index != 7 {
		t.Fatalf("index %d", index)
	}
	if flags, change := binary.NativeEndian.Uint32(info[8:12]), binary.NativeEndian.Uint32(info[12:16]); flags != unix.IFF_UP || change != unix.IFF_UP {
		t.Fatalf("flags %#x change %#x: only IFF_UP may change", flags, change)
	}
}

func TestLoopbackNetlinkErrorOfAnAnswer(t *testing.T) {
	acknowledgement := make([]byte, 4)
	if err := netlinkErrorOf(acknowledgement); err != nil {
		t.Fatalf("acknowledgement: %v", err)
	}
	refusal := make([]byte, 4)
	code := -int32(unix.EOPNOTSUPP)
	binary.NativeEndian.PutUint32(refusal, uint32(code))
	if err := netlinkErrorOf(refusal); err != syscall.Errno(unix.EOPNOTSUPP) {
		t.Fatalf("refusal: %v", err)
	}
}

// withHeaderLength rewrites nlmsg_len of the first message.
func withHeaderLength(message []byte, length uint32) []byte {
	binary.NativeEndian.PutUint32(message[0:4], length)
	return message
}

// Crafted and truncated dumps are errors, never a panic, an endless walk or a skipped link.
func TestLoopbackParserRefusesCraftedDumps(t *testing.T) {
	unpaddedLastAttribute := func() []byte {
		// IFLA_IFNAME "l" without padding, the last attribute of a message whose nlmsg_len ends right after it
		message := make([]byte, unix.NLMSG_HDRLEN+unix.SizeofIfInfomsg+unix.SizeofRtAttr+1)
		binary.NativeEndian.PutUint32(message[0:4], uint32(len(message)))
		binary.NativeEndian.PutUint16(message[4:6], unix.RTM_NEWLINK)
		attribute := message[unix.NLMSG_HDRLEN+unix.SizeofIfInfomsg:]
		binary.NativeEndian.PutUint16(attribute[0:2], uint16(len(attribute)))
		binary.NativeEndian.PutUint16(attribute[2:4], unix.IFLA_IFNAME)
		attribute[4] = 'l'
		// padding of the netlink message (nlmsg_len stays unaligned)
		return append(append(message, 0, 0, 0), doneMessage()...)
	}
	attributeAt := func(length uint16) []byte {
		message := linkMessage(1, "lo", unix.IFF_UP|unix.IFF_LOOPBACK)
		binary.NativeEndian.PutUint16(message[unix.NLMSG_HDRLEN+unix.SizeofIfInfomsg:], length)
		return message
	}
	errorMessage := func() []byte {
		message := make([]byte, unix.NLMSG_HDRLEN+4)
		binary.NativeEndian.PutUint32(message[0:4], uint32(len(message)))
		binary.NativeEndian.PutUint16(message[4:6], unix.NLMSG_ERROR)
		code := -int32(unix.EPERM)
		binary.NativeEndian.PutUint32(message[unix.NLMSG_HDRLEN:], uint32(code))
		return message
	}
	cases := map[string][]byte{
		"message longer than the dump":  withHeaderLength(linkMessage(1, "lo", unix.IFF_UP), 4096),
		"message shorter than a header": withHeaderLength(linkMessage(1, "lo", unix.IFF_UP), 3),
		"message without ifinfomsg":     withHeaderLength(linkMessage(1, "lo", unix.IFF_UP)[:unix.NLMSG_HDRLEN+8], unix.NLMSG_HDRLEN+8),
		"attribute length zero":         attributeAt(0),
		"attribute length below header": attributeAt(3),
		"attribute past the message":    attributeAt(200),
		"link without a name":           append(withHeaderLength(linkMessage(1, "", unix.IFF_UP)[:unix.NLMSG_HDRLEN+unix.SizeofIfInfomsg], unix.NLMSG_HDRLEN+unix.SizeofIfInfomsg), doneMessage()...),
		"error inside the dump":         append(linkMessage(1, "lo", unix.IFF_UP|unix.IFF_LOOPBACK), errorMessage()...),
	}
	for name, dump := range cases {
		links, err := parseLinkMessages(dump)
		if err == nil {
			t.Fatalf("%s: accepted, links %+v", name, links)
		}
	}
	// an unpadded last attribute is read, not a panic (syscall.ParseNetlinkRouteAttr slices past it)
	links, err := parseLinkMessages(unpaddedLastAttribute())
	if err != nil || len(links) != 1 || links[0].name != "l" {
		t.Fatalf("unpadded last attribute: %+v, %v", links, err)
	}
}

// A multipart dump keeps every link up to NLMSG_DONE; messages of other types are skipped, later ones ignored.
func TestLoopbackParserReadsAMultipartDump(t *testing.T) {
	noop := make([]byte, unix.NLMSG_HDRLEN)
	binary.NativeEndian.PutUint32(noop[0:4], uint32(len(noop)))
	binary.NativeEndian.PutUint16(noop[4:6], unix.NLMSG_NOOP)
	var dump []byte
	dump = append(dump, linkMessage(1, "lo", unix.IFF_LOOPBACK)...)
	dump = append(dump, noop...)
	dump = append(dump, linkMessage(2, "eth0", unix.IFF_UP)...)
	dump = append(dump, doneMessage()...)
	dump = append(dump, linkMessage(3, "after-done", unix.IFF_UP)...)
	links, err := parseLinkMessages(dump)
	if err != nil || len(links) != 2 || links[1].name != "eth0" {
		t.Fatalf("links %+v, %v", links, err)
	}
	if _, err := findOnlyLoopbackLink(links); err == nil || !strings.Contains(err.Error(), "eth0") {
		t.Fatalf("eth0 beside lo: %v", err)
	}
}

// A second lo, or an lo that is no loopback device, counts as another link.
func TestLoopbackRefusesAFakeOrSecondLoopback(t *testing.T) {
	cases := map[string][]sessionLink{
		"second lo":         {{1, "lo", unix.IFF_UP | unix.IFF_LOOPBACK}, {2, "lo", unix.IFF_UP | unix.IFF_LOOPBACK}},
		"lo not a loopback": {{1, "lo", unix.IFF_UP}},
	}
	for name, links := range cases {
		if _, err := findOnlyLoopbackLink(links); err == nil || !strings.Contains(err.Error(), "links other than lo (lo)") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
