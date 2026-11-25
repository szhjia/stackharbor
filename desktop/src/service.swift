import Foundation
import ServiceManagement
import Darwin

private final class AgentRemoval: @unchecked Sendable {
    let finished = DispatchSemaphore(value: 0)
    var error: Error?
}

// Executed in the application process, so SMAppService resolves this signed
// bundle rather than a helper bundle. C ABI avoids a runtime swift invocation.
@_cdecl("stackharbor_service")
public func stackharborService(_ operation: Int32, _ lockFD: Int32) -> UnsafeMutablePointer<CChar>? {
    let agent = SMAppService.agent(plistName: "com.xahacktech.stackharbor.engine.plist")
    let service = operation >= 10 ? SMAppService.mainApp : agent
    do {
        switch operation % 10 {
        case 1: if service.status == .notRegistered || service.status == .notFound { try service.register() }
        case 2: if service.status != .notRegistered && service.status != .notFound { try service.unregister() }
        case 3:
            // The caller holds the engine runtime lock for the whole operation.
            if operation == 3 && agent.status == .enabled {
                // Keep the same flock alive even if the caller times out.
                let lease = fcntl(lockFD, F_DUPFD_CLOEXEC, 0)
                guard lease >= 0 else {
                    throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
                }
                let removal = AgentRemoval()
                agent.unregister { error in
                    removal.error = error
                    close(lease)
                    removal.finished.signal()
                }
                guard removal.finished.wait(timeout: .now() + 5) == .success else {
                    throw NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError, userInfo: [
                        NSLocalizedDescriptionKey: "Timed out waiting for the old background registration to be removed."
                    ])
                }
                if let error = removal.error { throw error }
                return strdup("{\"status\":\"unregistered_for_refresh\"}")
            }
        case 4:
            // A previous status read cannot substitute for current consent.
            if operation == 4 && agent.status == .notRegistered { try agent.register() }
        default: break
        }
        let name: String
        switch service.status {
        case .notRegistered: name = "not_registered"
        case .enabled: name = "enabled"
        case .requiresApproval: name = "requires_approval"
        case .notFound: name = "not_found"
        @unknown default: name = "unknown"
        }
        return strdup("{\"status\":\"\(name)\"}")
    } catch {
        if operation == 4 {
            let failure = error as NSError
            let denied = failure.code == Int(kSMErrorLaunchDeniedByUser)
            if agent.status == .requiresApproval || denied {
                return strdup("{\"status\":\"requires_approval\"}")
            }
        }
        let object: [String: String] = ["error": error.localizedDescription]
        let data = try! JSONSerialization.data(withJSONObject: object)
        return strdup(String(decoding: data, as: UTF8.self))
    }
}
