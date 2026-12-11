package main

// Loopback of a session's network namespace (README "Session namespaces" › "gVisor releases"). The session init brings
// lo up and then proves the namespace holds lo only, up. gVisor releases differ here (measured):
//
//   - release-20261207.3: a new network namespace has lo down; RTM_NEWLINK and SIOCSIFFLAGS both bring it up;
//   - release-20261102.0: lo of a new network namespace is already up, SIOCSIFFLAGS answers ENOTTY, RTM_NEWLINK is
//     accepted (a no-op on a link that is up);
//   - with runsc --network=host a nested network namespace has no IP stack (no lo, AF_INET refused): refused.
//
// Netlink is therefore the primary path, the ioctl the fallback when netlink cannot set the link. Whatever path ran, the
// links are read back over netlink and the init fails unless lo is up and alone: the namespace itself is never given
// up, and a state that cannot be read never counts as up.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	// gvisorMinimumRelease is the oldest runsc release the session namespaces are tested on; gvisorTestedReleases every
	// release the W-S suite and the start probe passed on (runner/test/gvisor-namespaces.sh GVISOR_RELEASE).
	gvisorMinimumRelease  = "release-20261102.0"
	gvisorTestedReleases  = "release-20261102.0, release-20261207.3"
	loopbackInterfaceName = "lo"
)

// sessionLink is one link of the session's network namespace as RTM_GETLINK answers it.
type sessionLink struct {
	index int32
	name  string
	flags uint32
}

// loopbackUp brings lo up in the new network namespace and checks that it is the namespace's only link, up.
func loopbackUp() error {
	links, err := listSessionLinks()
	if err != nil {
		return loopbackFailure(fmt.Sprintf("the links of the session network namespace cannot be read (netlink RTM_GETLINK: %v)", err))
	}
	loopback, err := findOnlyLoopbackLink(links)
	if err != nil {
		return err
	}
	if loopback.flags&unix.IFF_UP == 0 {
		netlinkErr := setLinkUpByNetlink(loopback.index)
		if netlinkErr != nil {
			ioctlErr := setLoopbackUpByIoctl()
			if ioctlErr != nil {
				return loopbackFailure(fmt.Sprintf("lo cannot be brought up in the session network namespace (netlink RTM_NEWLINK: %v; ioctl SIOCSIFFLAGS: %v)",
					netlinkErr, ioctlErr))
			}
		}
		if links, err = listSessionLinks(); err != nil {
			return loopbackFailure(fmt.Sprintf("the links of the session network namespace cannot be read back (netlink RTM_GETLINK: %v)", err))
		}
		if loopback, err = findOnlyLoopbackLink(links); err != nil {
			return err
		}
	}
	if loopback.flags&unix.IFF_UP == 0 {
		return loopbackFailure(fmt.Sprintf("lo stays down in the session network namespace (flags %#x) although bringing it up answered no error", loopback.flags))
	}
	return nil
}

// findOnlyLoopbackLink answers lo when it is the only link: any other link means the namespace reaches more than
// itself, and a missing lo means it has no IP stack of its own.
func findOnlyLoopbackLink(links []sessionLink) (sessionLink, error) {
	var loopback *sessionLink
	var others []string
	for index := range links {
		if links[index].name == loopbackInterfaceName {
			loopback = &links[index]
			continue
		}
		others = append(others, links[index].name)
	}
	if len(others) > 0 {
		return sessionLink{}, loopbackFailure(fmt.Sprintf("the session network namespace holds links other than lo (%s)", strings.Join(others, ", ")))
	}
	if loopback == nil {
		return sessionLink{}, loopbackFailure("the session network namespace has no lo (runsc --network=host gives a nested network namespace no IP stack; run with the default --network=sandbox)")
	}
	return *loopback, nil
}

// loopbackFailure names the failing capability and the gVisor releases the runner is tested on; the runsc version is
// not readable from inside the sandbox.
func loopbackFailure(reason string) error {
	return fmt.Errorf("%s; session network namespaces need gVisor runsc %s or later (tested: %s)", reason,
		gvisorMinimumRelease, gvisorTestedReleases)
}

// listSessionLinks reads the links of the caller's network namespace (RTM_GETLINK dump).
func listSessionLinks() ([]sessionLink, error) {
	answer, err := syscall.NetlinkRIB(unix.RTM_GETLINK, unix.AF_UNSPEC)
	if err != nil {
		return nil, err
	}
	return parseLinkMessages(answer)
}

// parseLinkMessages decodes an RTM_GETLINK dump; a message it cannot read is an error, never a skipped link.
func parseLinkMessages(answer []byte) ([]sessionLink, error) {
	messages, err := syscall.ParseNetlinkMessage(answer)
	if err != nil {
		return nil, err
	}
	var links []sessionLink
	for index := range messages {
		message := &messages[index]
		switch message.Header.Type {
		case unix.NLMSG_DONE:
			return links, nil
		case unix.NLMSG_ERROR:
			return nil, netlinkErrorOf(message.Data)
		case unix.RTM_NEWLINK:
		default:
			continue
		}
		if len(message.Data) < unix.SizeofIfInfomsg {
			return nil, errors.New("a link message is too short")
		}
		link := sessionLink{
			index: int32(binary.NativeEndian.Uint32(message.Data[4:8])),
			flags: binary.NativeEndian.Uint32(message.Data[8:12]),
		}
		attributes, err := syscall.ParseNetlinkRouteAttr(message)
		if err != nil {
			return nil, err
		}
		for _, attribute := range attributes {
			if attribute.Attr.Type == unix.IFLA_IFNAME {
				link.name = strings.TrimRight(string(attribute.Value), "\x00")
			}
		}
		if link.name == "" {
			return nil, fmt.Errorf("link %d has no name", link.index)
		}
		links = append(links, link)
	}
	return links, nil
}

// netlinkErrorOf answers the errno of an NLMSG_ERROR payload (nil for an acknowledgement).
func netlinkErrorOf(data []byte) error {
	if len(data) < 4 {
		return errors.New("a netlink error message is too short")
	}
	code := int32(binary.NativeEndian.Uint32(data[:4]))
	if code == 0 {
		return nil
	}
	return syscall.Errno(-code)
}

// buildSetLinkUpRequest encodes RTM_NEWLINK for the link: IFF_UP set, no other flag changed, acknowledgement asked.
func buildSetLinkUpRequest(index int32, sequence uint32) []byte {
	request := make([]byte, unix.NLMSG_HDRLEN+unix.SizeofIfInfomsg)
	binary.NativeEndian.PutUint32(request[0:4], uint32(len(request)))
	binary.NativeEndian.PutUint16(request[4:6], unix.RTM_NEWLINK)
	binary.NativeEndian.PutUint16(request[6:8], unix.NLM_F_REQUEST|unix.NLM_F_ACK)
	binary.NativeEndian.PutUint32(request[8:12], sequence)
	info := request[unix.NLMSG_HDRLEN:]
	info[0] = unix.AF_UNSPEC
	binary.NativeEndian.PutUint32(info[4:8], uint32(index))
	binary.NativeEndian.PutUint32(info[8:12], unix.IFF_UP)
	binary.NativeEndian.PutUint32(info[12:16], unix.IFF_UP)
	return request
}

// setLinkUpByNetlink sets IFF_UP on the link with RTM_NEWLINK and waits for the kernel's acknowledgement.
func setLinkUpByNetlink(index int32) error {
	socket, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer unix.Close(socket)
	if err := unix.Bind(socket, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	const sequence = 1
	if err := unix.Sendto(socket, buildSetLinkUpRequest(index, sequence), 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	buffer := make([]byte, 4096)
	for {
		length, _, err := unix.Recvfrom(socket, buffer, 0)
		if err != nil {
			return err
		}
		messages, err := syscall.ParseNetlinkMessage(buffer[:length])
		if err != nil {
			return err
		}
		for _, message := range messages {
			if message.Header.Seq == sequence && message.Header.Type == unix.NLMSG_ERROR {
				return netlinkErrorOf(message.Data)
			}
		}
	}
}

// setLoopbackUpByIoctl is the fallback: SIOCSIFFLAGS on lo (ENOTTY on gVisor release-20261102.0).
func setLoopbackUpByIoctl() error {
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(socket)
	request, err := unix.NewIfreq(loopbackInterfaceName)
	if err != nil {
		return err
	}
	request.SetUint16(unix.IFF_UP | unix.IFF_LOOPBACK | unix.IFF_RUNNING)
	return unix.IoctlIfreq(socket, unix.SIOCSIFFLAGS, request)
}
