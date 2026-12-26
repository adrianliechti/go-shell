package shell

import "net/url"

// Slots in the stable WebView2 COM interfaces (IUnknown occupies 0..2).
const (
	coreAddNavigationStarting = 7
	coreAddNewWindowRequested = 44
	eventGetURI               = 3
	navigationPutCancel       = 8
	newWindowPutHandled       = 6
)

// Native events cover ordinary links, forms, JS navigation and redirects;
// NewWindowRequested also covers window.open, named targets and middle-clicks.
// Only top-level navigation is intercepted, leaving embedded content alone.
// Its work runs through dispatch, after the event returns.
func subscribeNavigation(core *comObject, base *url.URL, dispatch func(func()), navigate, openExternal func(string)) (func(), error) {
	return subscribeNavigationAllowing(core, func(rawURL string, _ bool) bool { return isAppNavigation(base, rawURL) }, dispatch, navigate, openExternal)
}

func subscribeNavigationAllowing(core *comObject, allow func(rawURL string, popup bool) bool, dispatch func(func()), navigate, openExternal func(string)) (func(), error) {
	stopNavigation, err := subscribeWebViewEvent(core, coreAddNavigationStarting, iidNavigationStarting, "NavigationStarting", func(args *comObject) uintptr {
		rawURL, hr := webViewString(args, eventGetURI)
		if int32(hr) < 0 {
			args.call(navigationPutCancel, 1)
			return hr
		}
		if allow(rawURL, false) || rawURL == "about:blank" {
			return 0
		}
		if hr := args.call(navigationPutCancel, 1); int32(hr) < 0 {
			return hr
		}
		dispatch(func() { openExternal(rawURL) })
		return 0
	})
	if err != nil {
		return nil, err
	}

	stopPopup, err := subscribeWebViewEvent(core, coreAddNewWindowRequested, iidNewWindowRequested, "NewWindowRequested", func(args *comObject) uintptr {
		// Claim the request before reading its URI, including empty popups.
		if hr := args.call(newWindowPutHandled, 1); int32(hr) < 0 {
			return hr
		}
		rawURL, hr := webViewString(args, eventGetURI)
		if int32(hr) < 0 || rawURL == "" || rawURL == "about:blank" {
			return hr
		}
		// Dispatch after the event returns to avoid re-entering WebView2.
		dispatch(func() {
			if allow(rawURL, true) {
				navigate(rawURL)
			} else {
				openExternal(rawURL)
			}
		})
		return 0
	})
	if err != nil {
		stopNavigation()
		return nil, err
	}
	return func() {
		stopPopup()
		stopNavigation()
	}, nil
}

var (
	iidNavigationStarting = comGUID{0x9adbe429, 0xf36d, 0x432b, [8]byte{0x9d, 0xdc, 0xf8, 0x88, 0x1f, 0xbd, 0x76, 0xe3}}
	iidNewWindowRequested = comGUID{0xd4c185fe, 0xc81c, 0x4989, [8]byte{0x97, 0xaf, 0x2d, 0x3f, 0xa7, 0xab, 0x56, 0x51}}
)
