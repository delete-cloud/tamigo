// swift-tools-version: 6.0
import PackageDescription

// iOS-only Swift bridge wrapping TamioOpenDAL.xcframework (Rust staticlib built
// by scripts/build-opendal-ios.sh) into a signed dynamic framework embedded by
// `mygo build -platform ios` under App.app/Frameworks/.
let package = Package(
    name: "Mobilebridge",
    platforms: [.iOS(.v17)],
    products: [.library(name: "Mobilebridge", type: .dynamic, targets: ["Mobilebridge"])],
    dependencies: [],
    targets: [
        .binaryTarget(
            name: "CTamioOpenDAL",
            path: "TamioOpenDAL.xcframework"
        ),
        .target(name: "Mobilebridge", dependencies: ["CTamioOpenDAL"]),
    ],
    swiftLanguageModes: [.v5]
)
