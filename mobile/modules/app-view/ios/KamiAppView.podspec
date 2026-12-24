Pod::Spec.new do |s|
  s.name = 'KamiAppView'
  s.version = '1.0.0'
  s.summary = 'Shows a Kami app from a folder on the phone, under its own origin'
  s.description = s.summary
  s.license = 'AGPL-3.0-or-later'
  s.author = 'Kami contributors'
  s.homepage = 'https://github.com/danduma/kami'
  s.platforms = { :ios => '16.4' }
  s.source = { :git => s.homepage }
  s.static_framework = true
  s.swift_version = '5.9'
  s.dependency 'ExpoModulesCore'
  s.frameworks = 'WebKit'
  s.source_files = '**/*.swift'
end
